package approvals

import (
	"errors"
	"testing"
	"time"

	"acorn/internal/domain"
)

// What a preset allowed can become a rule, when that changes something.
func TestRuleFromDecision(t *testing.T) {
	t.Parallel()
	s, st, b := newService(t)
	ctx := t.Context()
	b.ApprovalPreset = domain.PresetBalanced
	if err := st.UpdateBot(ctx, b.ID, func(x *domain.Bot) error { *x = b; return nil }); err != nil {
		t.Fatal(err)
	}
	req := execReq("make test")
	req.BotID, req.Timeout = b.ID, 50*time.Millisecond
	if d := s.Check(ctx, req); !d.Allowed || d.Outcome != OutcomePreset {
		t.Fatalf("%+v", d)
	}
	list, err := st.AutoDecisions(ctx, domain.AutoDecisionFilter{Limit: 10})
	if err != nil || len(list) != 1 {
		t.Fatalf("%d decisions, %v", len(list), err)
	}
	id := list[0].ID
	if d, err := s.AutoDecision(ctx, id); err != nil || len(d.RuleChoices) == 0 {
		t.Errorf("no rule is offered: %+v %v", d, err)
	}
	if _, err := s.RuleFromDecision(ctx, id, domain.ActionDeny, domain.RuleScope{Choice: "no such choice"}); !errors.Is(err, ErrNoRule) {
		t.Errorf("an unknown choice: %v", err)
	}
	if _, err := s.RuleFromDecision(ctx, id, domain.ActionDeny, domain.RuleScope{}); err != nil {
		t.Fatal(err)
	}
	if d := s.Check(ctx, req); d.Allowed || d.Outcome != OutcomeRule {
		t.Errorf("after the rule: %+v", d)
	}
	// An allow rule would lose against the one that blocks.
	if _, err := s.RuleFromDecision(ctx, id, domain.ActionAllow, domain.RuleScope{}); !errors.Is(err, ErrNoRule) {
		t.Errorf("a rule that changes nothing: %v", err)
	}
}
