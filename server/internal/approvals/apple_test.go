package approvals

import (
	"context"
	"testing"
	"time"

	"acorn/internal/domain"
)

func TestApplePresets(t *testing.T) {
	yes, no := true, false
	read := Request{Kind: KindApple, Server: "acorn", Tool: "mail_read", ReadOnly: &yes, Destructive: &no}
	change := Request{Kind: KindApple, Server: "acorn", Tool: "calendar_event_create", ReadOnly: &no, Destructive: &no}
	remove := Request{Kind: KindApple, Server: "acorn", Tool: "reminder_delete", ReadOnly: &no, Destructive: &yes}
	send := Request{Kind: KindApple, Server: "acorn", Tool: "message_send", ReadOnly: &no, Destructive: &no}
	const allow, ask = domain.ActionAllow, domain.ActionAsk
	for _, c := range []struct {
		preset string
		want   [4]string
	}{{domain.PresetBalanced, [4]string{allow, ask, ask, ask}}, {domain.PresetCareful, [4]string{allow, ask, ask, ask}}, {domain.PresetAutonomous, [4]string{allow, allow, ask, ask}}} {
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
	svc, st, b := newService(t)
	ctx := context.Background()
	no := false
	send := Request{BotID: b.ID, Kind: KindApple, Server: "acorn", Tool: "mail_send", Title: "Send a mail", Preview: "To: a@example.org", ReadOnly: &no}
	rule := func(id, action string, m domain.RuleMatch) {
		if err := st.CreateRule(ctx, domain.ApprovalRule{ID: id, Match: m, Action: action, CreatedAt: domain.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	rule("r1", domain.ActionAllow, domain.RuleMatch{Kind: KindApple, Tool: "mail_send"})
	if a, _, err := svc.Evaluate(ctx, send); err != nil || a != domain.ActionAsk {
		t.Fatalf("a rule allowed a mail: %s %v", a, err)
	}
	done := make(chan Decision, 1)
	go func() { done <- svc.Check(ctx, send) }()
	var pending []domain.ApprovalRequest
	for i := 0; i < 400 && len(pending) == 0; i++ {
		pending, _ = st.ApprovalRequests(ctx, domain.ApprovalPending, 10)
		time.Sleep(5 * time.Millisecond)
	}
	if len(pending) != 1 {
		t.Fatal("not pending")
	}
	if p := pending[0]; len(p.RuleChoices) != 0 || p.Summary != "send a mail" || p.Because == nil || p.Because.Kind != domain.BecauseTool ||
		len(p.Warnings) != 1 || p.Warnings[0].Kind != domain.WarnSends {
		t.Fatalf("card %+v", p.ApprovalDetails)
	}
	for _, o := range pending[0].Options {
		if o.ID == domain.DecisionAllowAlways {
			t.Error("the card offers Always allow")
		}
	}
	if _, err := svc.DecideWith(ctx, pending[0].ID, Answer{Decision: domain.DecisionAllowAlways, Scope: &domain.RuleScope{Choice: ChoiceTool, AllBots: true}}, "dev"); err != nil {
		t.Fatal(err)
	}
	if d := <-done; !d.Allowed {
		t.Fatalf("%+v", d)
	}
	if rules, _ := st.Rules(ctx); len(rules) != 1 {
		t.Fatalf("an old app made a rule: %d", len(rules))
	}
	rule("r2", domain.ActionDeny, domain.RuleMatch{Kind: KindApple, Tool: "mail_send"})
	if a, _, _ := svc.Evaluate(ctx, send); a != domain.ActionDeny {
		t.Fatalf("a deny rule must win: %s", a)
	}
}
