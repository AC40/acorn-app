package approvals

import (
	"context"
	"testing"

	"acorn/internal/domain"
)

func TestApplePresets(t *testing.T) {
	t.Parallel()
	read := Request{Kind: KindApple, Server: "acorn", Tool: "mail_read", Class: classReads}
	change := Request{Kind: KindApple, Server: "acorn", Tool: "calendar_event_create", Class: classWorks}
	remove := Request{Kind: KindApple, Server: "acorn", Tool: "reminder_delete", Class: classRemoves}
	send := Request{Kind: KindApple, Server: "acorn", Tool: "message_send", Class: classAsUser}
	const allow, ask = domain.ActionAllow, domain.ActionAsk
	for _, c := range []struct {
		preset domain.Preset
		want   [4]domain.RuleAction
	}{{domain.PresetBalanced, [4]domain.RuleAction{allow, ask, ask, ask}}, {domain.PresetCareful, [4]domain.RuleAction{allow, ask, ask, ask}}, {domain.PresetAutonomous, [4]domain.RuleAction{allow, allow, ask, ask}}} {
		for i, r := range []Request{read, change, remove, send} {
			if got := PresetAction(c.preset, r); got != c.want[i] {
				t.Errorf("%s %s: %s, want %s", c.preset, r.Tool, got, c.want[i])
			}
		}
	}
	if Risk(send) != domain.RiskMedium || Risk(remove) != domain.RiskHigh || Risk(read) != domain.RiskLow {
		t.Error("risk")
	}
}

// Neither a rule nor "Always allow" lets a mail or a delete go out alone.
func TestSendingNeedsAPersonEachTime(t *testing.T) {
	t.Parallel()
	svc, st, b := newService(t)
	ctx := context.Background()
	send := Request{BotID: b.ID, Kind: KindApple, Server: "acorn", Tool: "mail_send", Class: classAsUser, Title: "Send a mail", Preview: "To: a@example.org"}
	rule := func(id string, action domain.RuleAction, m domain.RuleMatch) {
		if err := st.CreateRule(ctx, domain.ApprovalRule{ID: id, Match: m, Action: action, CreatedAt: domain.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	rule("r1", domain.ActionAllow, domain.RuleMatch{Kind: KindApple, Tool: "mail_send"})
	if a, _, err := svc.evaluate(ctx, send); err != nil || a != domain.ActionAsk {
		t.Fatalf("a rule allowed a mail: %s %v", a, err)
	}
	done := make(chan Decision, 1)
	go func() { done <- svc.Check(ctx, send) }()
	p := pendingOne(t, svc)
	if len(p.RuleChoices) != 0 || p.Summary != "send a mail" || p.Because == nil || p.Because.Kind != domain.BecauseTool ||
		len(p.Warnings) != 1 || p.Warnings[0].Kind != domain.WarnSends {
		t.Fatalf("card %+v", p.ApprovalDetails)
	}
	for _, o := range p.Options {
		if o.ID == domain.DecisionAllowAlways {
			t.Error("the card offers Always allow")
		}
	}
	if _, err := svc.DecideWith(ctx, p.ID, Answer{Decision: domain.DecisionAllowAlways, Scope: &domain.RuleScope{Choice: ChoiceTool, AllBots: true}}, "dev"); err != nil {
		t.Fatal(err)
	}
	if d := <-done; !d.Allowed {
		t.Fatalf("%+v", d)
	}
	if rules, _ := st.Rules(ctx); len(rules) != 1 {
		t.Fatalf("an old app made a rule: %d", len(rules))
	}
	rule("r2", domain.ActionDeny, domain.RuleMatch{Kind: KindApple, Tool: "mail_send"})
	if a, _, _ := svc.evaluate(ctx, send); a != domain.ActionDeny {
		t.Fatalf("a deny rule must win: %s", a)
	}
}
