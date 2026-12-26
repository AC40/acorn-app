package approvals

import (
	"context"
	"errors"

	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/store"
)

// CreateRule stores a rule the user wrote.
func (s *Service) CreateRule(ctx context.Context, in domain.ApprovalRuleInput) (domain.ApprovalRule, error) {
	r := domain.ApprovalRule{ID: domain.NewID(), CreatedAt: domain.Now()}
	if err := s.applyRule(ctx, &r, in); err != nil {
		return r, err
	}
	return r, s.store.CreateRule(ctx, r)
}

// UpdateRule changes what in names and leaves the rest of the rule.
func (s *Service) UpdateRule(ctx context.Context, id string, in domain.ApprovalRuleInput) (domain.ApprovalRule, error) {
	r, err := s.store.Rule(ctx, id)
	if err != nil {
		return r, err
	}
	if err := s.applyRule(ctx, &r, in); err != nil {
		return r, err
	}
	return r, s.store.UpdateRule(ctx, r)
}

// DeleteRule puts a rule into the list of deleted things.
func (s *Service) DeleteRule(ctx context.Context, id string) error {
	r, err := s.store.Rule(ctx, id)
	if err != nil {
		return err
	}
	if err := s.store.DeleteRule(ctx, r.ID); err != nil {
		return err
	}
	s.ruleDeleted(ctx, r)
	s.bus.Publish(events.TypeDeletedChanged, struct{}{})
	return nil
}

func (s *Service) applyRule(ctx context.Context, r *domain.ApprovalRule, in domain.ApprovalRuleInput) error {
	if in.BotID.Set {
		r.BotID = nil
		if ref := in.BotID.Value; !in.BotID.Null && ref != "" {
			b, err := s.store.Bot(ctx, ref)
			if errors.Is(err, store.ErrNotFound) {
				return domain.Invalid("unknown bot " + ref)
			}
			if err != nil {
				return err
			}
			r.BotID = &b.ID
		}
	}
	if in.Match != nil {
		// An old client does not know "exact" and sends the rule back
		// without it. The same text would then become a wildcard pattern,
		// which can cover more; so the same pattern stays exact.
		exact := in.Match.Exact || (r.Match.Exact && in.Match.Pattern == r.Match.Pattern)
		r.Match = *in.Match
		r.Match.Exact = exact
	}
	if in.Action != nil {
		r.Action = *in.Action
	}
	if in.Description != nil {
		r.Description = *in.Description
	}
	if in.End != nil { // an ended rule counts again
		ends, _, err := s.newEnds(ctx, *in.End, nil)
		if err != nil {
			return err
		}
		r.Ends, r.EndedAt = ends, nil
	}
	return validAction(r.Action)
}

func validAction(a domain.RuleAction) error {
	switch a {
	case domain.ActionAllow, domain.ActionDeny, domain.ActionAsk:
		return nil
	}
	return domain.Invalid("action must be allow, deny or ask")
}
