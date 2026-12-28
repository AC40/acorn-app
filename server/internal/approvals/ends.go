package approvals

import (
	"context"
	"errors"
	"time"

	"acorn/internal/domain"
	"acorn/internal/store"
	"acorn/internal/usertz"
)

const EndedRuleTime = 7 * 24 * time.Hour

const clockSlack = 5 * time.Minute

var ErrBadEnd = errors.New("a rule can count for an hour, for today or always; on a card also until the work is done")

func EndChoices() []domain.RuleEndChoice {
	return []domain.RuleEndChoice{{ID: domain.EndHour, Title: "For 1 hour"}, {ID: domain.EndToday, Title: "Today"}, {ID: domain.EndNever, Title: "Always"}}
}

func (s *Service) endChoicesOf(ctx context.Context, r domain.ApprovalRequest) []domain.RuleEndChoice {
	out := EndChoices()
	ends, err := s.workOf(ctx, requestOf(r))
	if err != nil || ends == nil {
		return out
	}
	title := "Until this answer is done"
	if ends.TaskID != "" {
		title = "Until this task ends"
	}
	return append(out[:2:2], domain.RuleEndChoice{ID: domain.EndTask, Title: title}, out[2])
}

func (s *Service) workOf(ctx context.Context, req Request) (*domain.RuleEnds, error) {
	if thread := s.threadOf(ctx, req); thread != "" {
		t, err := s.store.TaskByThread(ctx, thread)
		if err == nil {
			if t.Ended() {
				return nil, nil
			}
			return &domain.RuleEnds{TaskID: t.ID}, nil
		}
		if !errors.Is(err, store.ErrNotFound) {
			return nil, err
		}
	}
	if req.TurnID == "" {
		return nil, nil
	}
	if runs, err := s.turnRuns(ctx, req.TurnID); err != nil || !runs {
		return nil, err
	}
	return &domain.RuleEnds{TurnID: req.TurnID}, nil
}

func (s *Service) turnRuns(ctx context.Context, id string) (bool, error) {
	t, err := s.store.Turn(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	return err == nil && t.Status == domain.TurnRunning && s.Engine.TurnAlive(id), err
}

func (s *Service) newEnds(ctx context.Context, end domain.RuleEnd, work *domain.ApprovalRequest) (ends *domain.RuleEnds, over bool, err error) {
	now := s.clock()
	at := now.Add(time.Hour)
	switch {
	case end == "" || end == domain.EndNever:
		return nil, false, nil
	case end == domain.EndHour:
	case end == domain.EndToday:
		local := now.In(usertz.Location(ctx, s.store))
		at = time.Date(local.Year(), local.Month(), local.Day()+1, 0, 0, 0, 0, local.Location()).UTC()
	case end == domain.EndTask && work != nil:
		ends, err := s.workOf(ctx, requestOf(*work))
		if err != nil || ends == nil {
			return nil, true, err
		}
		ends.From = now
		return ends, false, nil
	default:
		return nil, false, ErrBadEnd
	}
	return &domain.RuleEnds{From: now, At: &at}, false, nil
}

func (s *Service) over(ctx context.Context, r domain.ApprovalRule, now time.Time) (bool, error) {
	e := r.Ends
	switch {
	case r.EndedAt != nil:
		return true, nil
	case e == nil:
		return false, nil
	case e.TaskID != "":
		t, err := s.store.Task(ctx, e.TaskID)
		if errors.Is(err, store.ErrNotFound) {
			return true, nil
		}
		return err == nil && t.Ended(), err
	case e.TurnID != "":
		runs, err := s.turnRuns(ctx, e.TurnID)
		return err == nil && !runs, err
	case e.At == nil:
		return true, nil
	}
	return !now.Before(*e.At) || r.Action == domain.ActionAllow && now.Before(e.From.Add(-clockSlack)), nil
}

func (s *Service) Rules(ctx context.Context) ([]domain.ApprovalRule, error) {
	return s.recordEndedRules(ctx)
}

func (s *Service) recordEndedRules(ctx context.Context) ([]domain.ApprovalRule, error) {
	rules, err := s.store.Rules(ctx)
	if err != nil {
		return nil, err
	}
	now := s.clock()
	for i, r := range rules {
		if r.EndedAt != nil {
			continue
		}
		over, err := s.over(ctx, r, now)
		if err != nil {
			return nil, err
		}
		if over {
			rules[i].EndedAt = &now
			if err := s.store.EndRule(context.WithoutCancel(ctx), r.ID, now); err != nil {
				s.log.Error("approvals: end a rule", "err", err)
			}
		}
	}
	return rules, nil
}

func (s *Service) rulesFor(ctx context.Context, req Request) ([]domain.ApprovalRule, error) {
	all, err := s.Rules(ctx)
	if err != nil {
		return nil, err
	}
	return s.rulesOf(ctx, all, req)
}

func (s *Service) rulesOf(ctx context.Context, all []domain.ApprovalRule, req Request) ([]domain.ApprovalRule, error) {
	var out []domain.ApprovalRule
	for _, r := range all {
		if r.EndedAt != nil {
			continue
		}
		if e := r.Ends; e != nil && (e.TaskID != "" || e.TurnID != "") {
			work, err := s.workOf(ctx, req)
			if err != nil {
				return nil, err
			}
			if work == nil || work.TaskID != e.TaskID || work.TurnID != e.TurnID {
				continue
			}
		}
		out = append(out, r)
	}
	return out, nil
}

func (s *Service) pruneRules(ctx context.Context) error {
	if _, err := s.recordEndedRules(ctx); err != nil {
		return err
	}
	return s.store.PruneEndedRules(ctx, s.clock().Add(-EndedRuleTime))
}
