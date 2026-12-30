package acorntools_test

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"acorn/internal/approvals"
	"acorn/internal/domain"
)

func TestRoutineTriggerTools(t *testing.T) {
	t.Parallel()
	a, ctx := setup(t)
	b := mkBotWith(t, a, ctx, "Watcher", domain.BotPermissions{Shell: true}, domain.PresetAutonomous)
	ts, _ := a.BotTools.ToolsFor(ctx, b.ID)
	create, update, list := find(ts, "routine_create"), find(ts, "routine_update"), find(ts, "routine_list")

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

	r = call(t, ctx, list, b.ID, map[string]any{})
	if !strings.Contains(text(r), webhookID) || !strings.Contains(text(r), "Weekdays at 08:00") {
		t.Fatalf("list: %s", text(r))
	}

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

	r = call(t, ctx, update, b.ID, map[string]any{"id": rs[0].ID, "triggers": []map[string]any{
		{"id": got.Triggers[1].ID, "type": "watch", "watch": map[string]any{"kind": "command", "command": "df -h /", "everyMinutes": 15}}}})
	if r.IsError {
		t.Fatal(text(r))
	}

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

func TestTheScheduleIsDescribedOnceAndAcceptedInBothPlaces(t *testing.T) {
	t.Parallel()
	a, ctx := setup(t)
	b := mkBotWith(t, a, ctx, "Clock", domain.BotPermissions{}, domain.PresetAutonomous)
	ts, _ := a.BotTools.ToolsFor(ctx, b.ID)
	for _, name := range []string{"routine_create", "routine_update", "routine_suggest"} {
		var schema struct {
			Properties map[string]json.RawMessage `json:"properties"`
			Required   []string                   `json:"required"`
		}
		tool := find(ts, name)
		if err := json.Unmarshal(tool.InputSchema, &schema); err != nil {
			t.Fatal(err)
		}
		if n := strings.Count(string(tool.InputSchema), `"everySeconds":{`); n != 1 || !strings.Contains(string(schema.Properties["schedule"]), `"everySeconds":{`) {
			t.Errorf("%s describes the schedule %d times", name, n)
		}
		if name == "routine_update" && !slices.Equal(schema.Required, []string{"id"}) {
			t.Errorf("%s needs %v", name, schema.Required)
		}
	}
	cron := func(at string) map[string]any {
		return map[string]any{"type": "cron", "cron": at, "timezone": "Europe/Berlin"}
	}
	inside := func(at string) []map[string]any { return []map[string]any{{"type": "schedule", "schedule": cron(at)}} }
	starts := func() (out []string) {
		t.Helper()
		rs, err := a.Routines.List(ctx, b.ID)
		if err != nil || len(rs) != 1 {
			t.Fatalf("%d routines, %v", len(rs), err)
		}
		for _, tr := range rs[0].Triggers {
			out = append(out, tr.Schedule.Cron)
		}
		return out
	}
	if r := call(t, ctx, find(ts, "routine_create"), b.ID, map[string]any{"name": "News", "prompt": "Read the news.", "schedule": cron("0 8 * * 1-5"), "triggers": inside("0 10 * * 0,6")}); r.IsError {
		t.Fatal(text(r))
	}
	if got := starts(); !slices.Equal(got, []string{"0 8 * * 1-5", "0 10 * * 0,6"}) {
		t.Errorf("made with %v", got)
	}
	rs, _ := a.Routines.List(ctx, b.ID)
	for _, c := range []struct {
		in   map[string]any
		want []string
	}{
		{map[string]any{"schedule": cron("0 9 * * 1-5")}, []string{"0 9 * * 1-5", "0 10 * * 0,6"}},
		{map[string]any{"name": "Headlines"}, []string{"0 9 * * 1-5", "0 10 * * 0,6"}},
		{map[string]any{"triggers": inside("30 7 * * *")}, []string{"30 7 * * *"}},
	} {
		c.in["id"] = rs[0].ID
		if r := call(t, ctx, find(ts, "routine_update"), b.ID, c.in); r.IsError {
			t.Fatal(text(r))
		}
		if got := starts(); !slices.Equal(got, c.want) {
			t.Errorf("after %v: %v, want %v", c.in, got, c.want)
		}
	}
	if rs, _ = a.Routines.List(ctx, b.ID); rs[0].Name != "Headlines" || rs[0].Prompt != "Read the news." {
		t.Errorf("a change took more along: %+v", rs[0])
	}
}
