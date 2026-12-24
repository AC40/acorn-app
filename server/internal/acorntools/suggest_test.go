package acorntools_test

import (
	"encoding/json"
	"strings"
	"testing"

	"acorn/internal/domain"
)

func TestRoutineSuggestAndOptions(t *testing.T) {
	a, ctx := setup(t)
	preset := domain.PresetAutonomous
	name := "Suggester"
	perms := domain.BotPermissions{Shell: true}
	b, err := a.Bots.Create(ctx, domain.BotInput{Name: &name, Brain: &domain.Brain{Kind: "acp", AgentID: "fake", Model: "big"}, Permissions: &perms, ApprovalPreset: &preset})
	if err != nil {
		t.Fatal(err)
	}
	ts, _ := a.Tools.ToolsFor(ctx, b.ID)
	suggest, create, update := find(ts, "routine_suggest"), find(ts, "routine_create"), find(ts, "routine_update")
	args := map[string]any{"name": "Morning news", "prompt": "Read the news.", "reason": "You ask for it every day.",
		"schedule": map[string]any{"type": "cron", "cron": "0 8 * * *"}, "beside": true, "maxRuns": 5}
	r := call(t, ctx, suggest, b.ID, args)
	if r.IsError || !strings.Contains(text(r), "Every day at 08:00") {
		t.Fatalf("suggest: %s", text(r))
	}
	if rs, _ := a.Routines.List(ctx, b.ID); len(rs) != 0 {
		t.Fatal("a suggestion made a routine")
	}
	items, _ := a.Store.ItemsByKind(ctx, b.ThreadID, []string{domain.KindRoutineSuggestion}, 0, 10)
	var d domain.RoutineSuggestionData
	if len(items) != 1 || json.Unmarshal(items[0].Data, &d) != nil {
		t.Fatalf("items %+v", items)
	}
	if d.State != domain.SuggestionOpen || !d.Routine.Beside || d.Routine.MaxRuns != 5 || d.Reason == "" || d.Routine.BotID != b.ID ||
		!strings.Contains(domain.Deref(items[0].Text), "Morning news") {
		t.Fatalf("data %+v", d)
	}
	// Not twice, and never without a start.
	if r := call(t, ctx, suggest, b.ID, args); !r.IsError || !strings.Contains(text(r), "already in the chat") {
		t.Fatalf("second: %s", text(r))
	}
	if r := call(t, ctx, suggest, b.ID, map[string]any{"name": "x", "prompt": "y", "reason": "z"}); !r.IsError {
		t.Fatalf("no start: %s", text(r))
	}
	d.State = domain.SuggestionDismissed
	items[0].Data = domain.MustJSON(d)
	_ = a.Writer.Update(ctx, &items[0])
	if r := call(t, ctx, suggest, b.ID, args); !r.IsError || !strings.Contains(text(r), "already said no") {
		t.Fatalf("after no: %s", text(r))
	}

	args["endsAt"], args["model"], args["missed"] = "2099-01-02", "small", "tell"
	if r := call(t, ctx, create, b.ID, args); r.IsError {
		t.Fatalf("create: %s", text(r))
	}
	rs, _ := a.Routines.List(ctx, b.ID)
	o := rs[0].RoutineOptions
	if len(rs) != 1 || !o.Beside || o.Missed != "tell" || o.EndsAt == nil || o.Brain == nil || o.Brain.Model != "small" || o.Brain.AgentID != "fake" {
		t.Fatalf("options %+v", o)
	}
	if r := call(t, ctx, update, b.ID, map[string]any{"id": rs[0].ID, "endsAt": "", "model": "", "maxRuns": 0, "beside": false}); r.IsError {
		t.Fatalf("update: %s", text(r))
	}
	got, _ := a.Routines.Get(ctx, rs[0].ID)
	if o := got.RoutineOptions; o.Beside || o.EndsAt != nil || o.Brain != nil || o.MaxRuns != 0 || o.Missed != "tell" {
		t.Fatalf("options after update %+v", o)
	}
}
