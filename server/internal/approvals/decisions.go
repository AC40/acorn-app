package approvals

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"time"

	"acorn/internal/domain"
)

// The list of what was decided without the user, and the rules made from it.

// recordedPreview is how much of a command or text the list keeps.
const recordedPreview = 4000

// AutoDecisionTime is how long the list keeps a decision.
const AutoDecisionTime = 60 * 24 * time.Hour

// lists reports whether a decision is worth a line: everything but reading.
func lists(req Request) bool {
	if req.readOnly() {
		return false
	}
	return req.Kind != KindRead && req.Kind != KindSearch && req.Kind != KindThink
}

func (s *Service) record(ctx context.Context, req Request, action domain.RuleAction, by string, because *domain.ApprovalBecause, ar *domain.ApprovalRequest, from []string) {
	if by != domain.ByReview && action == domain.ActionAllow && !lists(req) {
		return
	}
	ctx = context.WithoutCancel(ctx)
	d := domain.AutoDecision{ID: domain.NewID(), At: domain.Now(), BotID: req.BotID, ThreadID: s.threadOf(ctx, req), TurnID: req.TurnID,
		Kind: req.Kind, Server: req.Server, Tool: req.Tool, Class: req.Class, Title: cmp.Or(req.Title, req.Tool), Summary: Summary(req),
		Preview: domain.StrPtr(domain.Truncate(s.Scrub(ctx, req.Preview), recordedPreview)), Risk: Risk(req),
		Decision: action, By: by, Outside: from}
	if raw := s.Scrub(ctx, string(req.Input)); len(raw) <= 16000 && json.Valid([]byte(raw)) {
		d.Input = json.RawMessage(raw)
	}
	switch {
	case by == domain.ByReview && req.Review != nil:
		d.Reason = req.Review.Reason
		if ar != nil {
			d.RequestID = &ar.ID
		}
	case by == domain.ByRule && because != nil:
		d.RuleID, d.Reason = &because.RuleID, because.Text
		if r, err := s.store.Rule(ctx, because.RuleID); err == nil {
			d.Reason = r.Description
		}
	default:
		d.Reason = presetNames[because.Preset]
	}
	if err := s.store.AddAutoDecision(ctx, d); err != nil {
		s.log.Error("approvals: list a decision", "err", err)
	}
}

// AutoDecision returns one decision with the rules it can become.
func (s *Service) AutoDecision(ctx context.Context, id string) (domain.AutoDecision, error) {
	d, err := s.store.AutoDecision(ctx, id)
	if err != nil {
		return d, err
	}
	choices, no := decisionChoices(d)
	for _, c := range choices {
		d.RuleChoices = append(d.RuleChoices, c.RuleChoice)
	}
	d.NoRule = no
	if len(choices) > 0 {
		d.EndChoices = EndChoices()
	}
	return d, nil
}

// ErrNoRule: this decision cannot become the rule that was asked for.
var ErrNoRule = errors.New("no rule can be made from this")

func autoRequest(d domain.AutoDecision) domain.ApprovalRequest {
	return domain.ApprovalRequest{BotID: d.BotID, Kind: d.Kind, Server: d.Server, Tool: d.Tool, Class: d.Class, Title: d.Title, Input: d.Input, Preview: d.Preview}
}

// decisionChoices lists the rules a decision can become, or says why there are
// none. For "ask" and "block" the narrow ones cover as much as the wide ones:
// any match counts there.
func decisionChoices(d domain.AutoDecision) ([]choice, string) {
	r := autoRequest(d)
	if d.Class.Asks == domain.Person {
		return nil, "This always asks. No rule changes that."
	}
	req := requestOf(r)
	var out []choice
	for _, c := range allChoices(r) {
		if ruleMatches(c.rule(&r.BotID, domain.ActionDeny, nil), req) {
			c.AllBots = true
			out = append(out, c)
		}
	}
	if len(out) == 0 {
		return nil, "No rule can cover this."
	}
	return out, ""
}

// RuleFromDecision makes a rule out of a decision: allow it, always ask, or
// block it from now on.
func (s *Service) RuleFromDecision(ctx context.Context, id string, action domain.RuleAction, scope domain.RuleScope) (domain.ApprovalRule, error) {
	d, err := s.store.AutoDecision(ctx, id)
	if err != nil {
		return domain.ApprovalRule{}, err
	}
	if err := validAction(action); err != nil {
		return domain.ApprovalRule{}, err
	}
	ends, _, err := s.newEnds(ctx, scope.End, nil)
	if err != nil {
		return domain.ApprovalRule{}, err
	}
	rules, err := s.rulesFor(ctx, requestOf(autoRequest(d)))
	if err != nil {
		return domain.ApprovalRule{}, err
	}
	choices, _ := decisionChoices(d)
	for _, c := range choices {
		if c.ID != scope.Choice && (scope.Choice != "" || !c.standard) {
			continue
		}
		bot := &d.BotID
		if scope.AllBots {
			bot = nil
		}
		rule := c.rule(bot, action, ends)
		// The rule has to change what happens next time.
		if !wins(rules, rule, requestOf(autoRequest(d))) {
			return rule, ErrNoRule
		}
		if err := s.store.CreateRule(ctx, rule); err != nil {
			return rule, err
		}
		return rule, s.store.SetAutoDecisionRule(ctx, id, rule.ID)
	}
	return domain.ApprovalRule{}, ErrNoRule
}

// RunSafety removes old decisions and marks once a day until ctx ends.
func (s *Service) RunSafety(ctx context.Context) {
	t := time.NewTicker(24 * time.Hour)
	defer t.Stop()
	for {
		now := domain.Now()
		if err := s.store.PruneSafety(ctx, now.Add(-AutoDecisionTime), now.Add(-AutoDecisionTime)); err != nil && ctx.Err() == nil {
			s.log.Error("approvals: remove old decisions", "err", err)
		}
		if err := s.pruneRules(ctx); err != nil && ctx.Err() == nil {
			s.log.Error("approvals: remove ended rules", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
