package acorntools_test

import (
	"strings"
	"testing"

	"acorn/internal/domain"
)

func TestRoutineListNeedsManageBotsForOthers(t *testing.T) {
	t.Parallel()
	a, ctx := setup(t)
	ada := mkBot(t, a, ctx, "Ada", domain.BotPermissions{MessageBots: true})
	bob := mkBot(t, a, ctx, "Bob", domain.BotPermissions{})
	boss := mkBot(t, a, ctx, "Boss", domain.BotPermissions{ManageBots: true})
	ids := map[string]string{}
	for _, b := range []domain.Bot{ada, bob} {
		r, err := a.Routines.Create(ctx, domain.RoutineInput{BotID: b.ID, Name: "Of " + b.Name, Prompt: "The plan of " + b.Name, Enabled: true,
			Triggers: []domain.Trigger{{Type: domain.TriggerWebhook}}}, "user")
		if err != nil {
			t.Fatal(err)
		}
		ids[b.ID] = r.ID
	}
	list := func(as domain.Bot, args map[string]any) (string, bool) {
		ts, err := a.BotTools.ToolsFor(ctx, as.ID)
		if err != nil {
			t.Fatal(err)
		}
		res := call(t, ctx, find(ts, "routine_list"), as.ID, args)
		return text(res), res.IsError
	}
	for _, ref := range []string{"@bob", "bob", bob.ID} {
		out, refused := list(ada, map[string]any{"bot": ref})
		if !refused || !strings.Contains(out, "only manage your own routines") || strings.Contains(out, "plan of Bob") || strings.Contains(out, ids[bob.ID]) {
			t.Errorf("ada asks for %s: %s", ref, out)
		}
	}
	for _, args := range []map[string]any{{}, {"bot": ""}, {"bot": "@ada"}, {"bot": ada.ID}} {
		if out, refused := list(ada, args); refused || !strings.Contains(out, "plan of Ada") || strings.Contains(out, "plan of Bob") {
			t.Errorf("ada's own, %v: %s", args, out)
		}
	}
	if out, refused := list(boss, map[string]any{"bot": "@bob"}); refused || !strings.Contains(out, "plan of Bob") || strings.Contains(out, "plan of Ada") {
		t.Errorf("with Manage bots: %s", out)
	}
	ts, _ := a.BotTools.ToolsFor(ctx, ada.ID)
	for tool, args := range map[string]map[string]any{
		"routine_update": {"id": ids[bob.ID], "prompt": "Mine"}, "routine_delete": {"id": ids[bob.ID]}, "routine_run": {"id": ids[bob.ID]},
		"routine_create": {"bot": "@bob", "name": "X", "prompt": "Y", "schedule": map[string]any{"type": "interval", "everySeconds": 86400}},
	} {
		if tool == "routine_delete" {
			_, res := cardsFor(t, a, ctx, ada, tool, args, domain.DecisionAllowOnce)
			if !res.IsError {
				t.Errorf("%s: %s", tool, text(res))
			}
			continue
		}
		if res := call(t, ctx, find(ts, tool), ada.ID, args); !res.IsError {
			t.Errorf("%s: %s", tool, text(res))
		}
	}
}
