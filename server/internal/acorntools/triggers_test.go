package acorntools_test

import (
	"slices"
	"strings"
	"testing"

	"acorn/internal/approvals"
	"acorn/internal/domain"
)

// Bots make triggers with routine_create / routine_update; a watch that
// runs a command always asks, even for an autonomous bot.
func TestRoutineTriggerTools(t *testing.T) {
	t.Parallel()
	a, ctx := setup(t)
	b := mkBotWith(t, a, ctx, "Watcher", domain.BotPermissions{Shell: true}, domain.PresetAutonomous)
	ts, _ := a.BotTools.ToolsFor(ctx, b.ID)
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
	r = during(t, a, ctx, b, "routine_update", map[string]any{"id": rs[0].ID, "triggers": []map[string]any{
		{"id": webhookID, "type": "webhook"},
		{"type": "watch", "watch": map[string]any{"kind": "command", "command": "df -h /", "everyMinutes": 15}}}}, func(r domain.ApprovalRequest) {
		if r.Tool != "routine_watch_command" || domain.Deref(r.Preview) != "df -h /" {
			t.Errorf("card %+v", r)
		}
		if slices.ContainsFunc(r.Options, func(o domain.ApprovalOption) bool { return o.Kind == domain.DecisionAllowAlways }) {
			t.Error("a command watch offers Always allow")
		}
		decide(t, a, ctx, r.ID, approvals.Answer{Decision: domain.DecisionAllowOnce})
	})
	if r.IsError {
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
	r = during(t, a, ctx, b, "routine_create", map[string]any{"name": "Rm", "prompt": "x",
		"triggers": []map[string]any{{"type": "watch", "watch": map[string]any{"kind": "command", "command": "rm -rf ~"}}}}, func(r domain.ApprovalRequest) {
		decide(t, a, ctx, r.ID, approvals.Answer{Decision: domain.DecisionDeny})
	})
	if !r.IsError || !strings.Contains(text(r), "did not allow") {
		t.Fatalf("denied: %s", text(r))
	}
	if rs, _ := a.Routines.List(ctx, b.ID); len(rs) != 1 {
		t.Fatalf("a denied routine was made: %d", len(rs))
	}

	// Without shell a bot cannot watch a command; without network or shell no page.
	plain := mkBot(t, a, ctx, "Plain", domain.BotPermissions{})
	pts, _ := a.BotTools.ToolsFor(ctx, plain.ID)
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
