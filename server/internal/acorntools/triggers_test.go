package acorntools_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"acorn/internal/app"
	"acorn/internal/domain"
	"acorn/internal/tools"
)

func waitPending(t *testing.T, a *app.App, ctx context.Context) []domain.ApprovalRequest {
	t.Helper()
	var pending []domain.ApprovalRequest
	deadline := time.Now().Add(5 * time.Second)
	for len(pending) == 0 && time.Now().Before(deadline) {
		pending, _ = a.Store.ApprovalRequests(ctx, domain.ApprovalPending, 10)
		time.Sleep(10 * time.Millisecond)
	}
	return pending
}

// Bots make triggers with routine_create / routine_update; a watch that
// runs a command always asks, even for an autonomous bot.
func TestRoutineTriggerTools(t *testing.T) {
	a, ctx := setup(t)
	preset := domain.PresetAutonomous
	name := "Watcher"
	perms := domain.BotPermissions{Shell: true}
	b, err := a.Bots.Create(ctx, domain.BotInput{Name: &name, Brain: &domain.Brain{Kind: "acp", AgentID: "fake"}, Permissions: &perms, ApprovalPreset: &preset})
	if err != nil {
		t.Fatal(err)
	}
	ts, _ := a.Tools.ToolsFor(ctx, b.ID)
	create, update, list := find(ts, "routine_create"), find(ts, "routine_update"), find(ts, "routine_list")

	// A webhook and a schedule, no approval needed for an autonomous bot.
	r := call(t, ctx, create, b.ID, map[string]any{"name": "Deploys", "prompt": "Check the deploy.",
		"triggers": []map[string]any{{"type": "webhook"}, {"type": "schedule", "schedule": map[string]any{"type": "cron", "cron": "0 8 * * 1-5"}}}})
	if r.IsError || !strings.Contains(text(r), "Webhook address: /hooks/routines/") || strings.Contains(text(r), "acw_") {
		t.Fatalf("create: %s", text(r))
	}
	rs, _ := a.Routines.List(ctx, b.ID)
	if len(rs) != 1 || len(rs[0].Triggers) != 2 {
		t.Fatalf("routines %+v", rs)
	}
	webhookID := rs[0].Triggers[0].ID

	// A url watch needs network (or shell); this bot has shell. A watch of
	// a page with no network or shell is refused for another bot.
	r = call(t, ctx, list, b.ID, map[string]any{})
	if !strings.Contains(text(r), webhookID) || !strings.Contains(text(r), "Weekdays at 08:00") {
		t.Fatalf("list: %s", text(r))
	}

	// Adding a command watch (keeping the webhook) asks the user every time.
	done := make(chan tools.Result, 1)
	go func() {
		done <- call(t, ctx, update, b.ID, map[string]any{"id": rs[0].ID, "triggers": []map[string]any{
			{"id": webhookID, "type": "webhook"},
			{"type": "watch", "watch": map[string]any{"kind": "command", "command": "df -h /", "everyMinutes": 15}}}})
	}()
	pending := waitPending(t, a, ctx)
	if len(pending) != 1 || pending[0].Tool != "routine_watch_command" || domain.Deref(pending[0].Preview) != "df -h /" {
		t.Fatalf("pending %+v", pending)
	}
	for _, o := range pending[0].Options {
		if o.Kind == domain.DecisionAllowAlways {
			t.Fatal("a command watch offers Always allow")
		}
	}
	a.Approvals.Decide(ctx, pending[0].ID, domain.DecisionAllowOnce, "", "test")
	if r := <-done; r.IsError {
		t.Fatal(text(r))
	}
	got, _ := a.Routines.Get(ctx, rs[0].ID)
	if len(got.Triggers) != 2 || got.Triggers[0].ID != webhookID || got.Triggers[1].Watch.EverySeconds != 900 {
		t.Fatalf("triggers %+v", got.Triggers)
	}

	// Saving the same command again does not ask.
	r = call(t, ctx, update, b.ID, map[string]any{"id": rs[0].ID, "triggers": []map[string]any{
		{"id": got.Triggers[1].ID, "type": "watch", "watch": map[string]any{"kind": "command", "command": "df -h /", "everyMinutes": 15}}}})
	if r.IsError {
		t.Fatal(text(r))
	}

	// A denied command watch is not made.
	go func() {
		done <- call(t, ctx, create, b.ID, map[string]any{"name": "Rm", "prompt": "x",
			"triggers": []map[string]any{{"type": "watch", "watch": map[string]any{"kind": "command", "command": "rm -rf ~"}}}})
	}()
	pending = waitPending(t, a, ctx)
	a.Approvals.Decide(ctx, pending[0].ID, domain.DecisionDeny, "", "test")
	if r := <-done; !r.IsError || !strings.Contains(text(r), "did not allow") {
		t.Fatalf("denied: %s", text(r))
	}
	if rs, _ := a.Routines.List(ctx, b.ID); len(rs) != 1 {
		t.Fatalf("a denied routine was made: %d", len(rs))
	}

	// Without shell a bot cannot watch a command; without network or shell no page.
	plain := mkBot(t, a, ctx, "Plain", domain.BotPermissions{})
	pts, _ := a.Tools.ToolsFor(ctx, plain.ID)
	r = call(t, ctx, find(pts, "routine_create"), plain.ID, map[string]any{"name": "P", "prompt": "x",
		"triggers": []map[string]any{{"type": "watch", "watch": map[string]any{"kind": "url", "url": "https://example.com"}}}})
	if !r.IsError || !strings.Contains(text(r), "may not use the network") {
		t.Fatalf("plain url watch: %s", text(r))
	}
	r = call(t, ctx, find(pts, "routine_create"), plain.ID, map[string]any{"name": "P", "prompt": "x"})
	if !r.IsError {
		t.Fatal("a routine without schedule or triggers was made")
	}
}
