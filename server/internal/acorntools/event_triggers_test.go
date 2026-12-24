package acorntools_test

import (
	"strings"
	"testing"

	"acorn/internal/domain"
	"acorn/internal/tools"
)

// A bot finds the accounts, but uses one only after the user allowed it;
// another filter is another question.
func TestEventTriggerTools(t *testing.T) {
	a, ctx := setup(t)
	preset, name := domain.PresetAutonomous, "Mailer"
	b, err := a.Bots.Create(ctx, domain.BotInput{Name: &name, Brain: &domain.Brain{Kind: "acp", AgentID: "fake"}, ApprovalPreset: &preset})
	if err != nil {
		t.Fatal(err)
	}
	ts, _ := a.Tools.ToolsFor(ctx, b.ID)
	create, update, sources := find(ts, "routine_create"), find(ts, "routine_update"), find(ts, "event_sources")
	mail := func(from string) []map[string]any {
		return []map[string]any{{"type": "event", "event": map[string]any{"source": "email", "events": []string{"message.received"},
			"filters": []map[string]any{{"field": "from", "values": []string{from}}}}}}
	}
	args := map[string]any{"name": "Bills", "prompt": "Read the bill.", "triggers": mail("bank.test")}
	if r := call(t, ctx, sources, b.ID, map[string]any{}); !strings.Contains(text(r), "must connect Email first") || !strings.Contains(text(r), "may not use the calendar") {
		t.Fatal(text(r))
	}
	if r := call(t, ctx, create, b.ID, args); !r.IsError || !strings.Contains(text(r), "must connect Email first") {
		t.Fatal(text(r))
	}
	if r := call(t, ctx, create, b.ID, map[string]any{"name": "Soon", "prompt": "x", "triggers": []map[string]any{{"type": "event",
		"event": map[string]any{"source": "calendar", "events": []string{"event.starts_soon"}}}}}); !r.IsError || !strings.Contains(text(r), "may not use the calendar") {
		t.Fatal(text(r))
	}
	acc := domain.MailAccount{ID: domain.NewID(), Address: "me@home.test", Auth: domain.MailAuthPassword, IMAP: domain.MailServer{Host: "127.0.0.1", Port: 1}, CreatedAt: domain.Now()}
	if err := a.Store.SaveMailAccount(ctx, acc, []byte("very-secret")); err != nil {
		t.Fatal(err)
	}
	if r := call(t, ctx, sources, b.ID, map[string]any{}); !strings.Contains(text(r), "me@home.test") || strings.Contains(text(r), "very-secret") {
		t.Fatal(text(r))
	}
	ask := func(tool *tools.Tool, args map[string]any, decision string) tools.Result {
		t.Helper()
		done := make(chan tools.Result, 1)
		go func() { done <- call(t, ctx, tool, b.ID, args) }()
		p := waitPending(t, a, ctx)
		if len(p) != 1 || p[0].Tool != "routine_event" || !strings.Contains(domain.Deref(p[0].Preview), "me@home.test: New mail, sender is") {
			t.Fatalf("pending %+v", p)
		}
		a.Approvals.Decide(ctx, p[0].ID, decision, "", "test")
		return <-done
	}
	if r := ask(create, args, domain.DecisionDeny); !r.IsError || !strings.Contains(text(r), "did not allow") {
		t.Fatal(text(r))
	}
	if r := ask(create, args, domain.DecisionAllowOnce); r.IsError || !strings.Contains(text(r), "from now on") {
		t.Fatal(text(r))
	}
	rs, _ := a.Routines.List(ctx, b.ID)
	if len(rs) != 1 || rs[0].Triggers[0].Event.AccountID != acc.ID {
		t.Fatalf("%+v", rs)
	}
	same := mail("bank.test")
	same[0]["id"] = rs[0].Triggers[0].ID
	if r := call(t, ctx, update, b.ID, map[string]any{"id": rs[0].ID, "triggers": same}); r.IsError {
		t.Fatal(text(r))
	}
	if r := ask(update, map[string]any{"id": rs[0].ID, "triggers": mail("example.com")}, domain.DecisionAllowOnce); r.IsError {
		t.Fatal(text(r))
	}
}
