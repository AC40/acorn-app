package acorntools_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"acorn/internal/app"
	"acorn/internal/approvals"
	"acorn/internal/domain"
	"acorn/internal/tools"
)

func cardsFor(t *testing.T, a *app.App, ctx context.Context, bot domain.Bot, tool string, args any, decision string) (cards []domain.ApprovalRequest, res tools.Result) {
	t.Helper()
	ts, err := a.BotTools.ToolsFor(ctx, bot.ID)
	if err != nil {
		t.Fatal(err)
	}
	tl := find(ts, tool)
	if tl == nil {
		t.Fatalf("no tool %s", tool)
	}
	raw, _ := json.Marshal(args)
	type out struct {
		r   tools.Result
		err error
	}
	ch := make(chan out, 1)
	go func() {
		r, err := tl.Handler(ctx, tools.Call{Session: domain.ChatSession(bot.ID), Args: raw})
		ch <- out{r, err}
	}()
	for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		select {
		case o := <-ch:
			if o.err != nil {
				t.Fatal(o.err)
			}
			return cards, o.r
		default:
		}
		pending, _ := a.Store.ApprovalRequests(ctx, domain.ApprovalPending, 10)
		for _, r := range pending {
			cards = append(cards, r)
			decide(t, a, ctx, r.ID, approvals.Answer{Decision: decision})
		}
	}
	t.Fatalf("%s: no answer", tool)
	return nil, tools.Result{}
}

func TestWhichToolsAskOnWhichLevel(t *testing.T) {
	t.Parallel()
	all := []domain.Preset{domain.PresetCareful, domain.PresetBalanced, domain.PresetAutonomous}
	onlyCareful := map[domain.Preset]bool{domain.PresetCareful: true}
	notAutonomous := map[domain.Preset]bool{domain.PresetCareful: true, domain.PresetBalanced: true}
	for _, level := range all {
		t.Run(string(level), func(t *testing.T) {
			t.Parallel()
			a, ctx := setup(t)
			if rules, err := a.Approvals.Rules(ctx); err != nil || len(rules) != 0 {
				t.Fatalf("a new server has rules: %+v %v", rules, err)
			}
			ada := mkBot(t, a, ctx, "Ada", domain.BotPermissions{})
			bob := mkBot(t, a, ctx, "Bob", domain.BotPermissions{})
			boss := mkBotWith(t, a, ctx, "Boss", domain.BotPermissions{ManageBots: true}, level)
			g, err := a.Groups.Create(ctx, domain.GroupInput{Name: domain.Ptr("Pair"), MemberIDs: []string{ada.ID, bob.ID}})
			if err != nil {
				t.Fatal(err)
			}
			r, err := a.Routines.Create(ctx, domain.RoutineInput{BotID: boss.ID, Name: "Old", Prompt: "Look", Enabled: true,
				Triggers: []domain.Trigger{{Type: domain.TriggerSchedule, Schedule: &domain.Schedule{Type: domain.ScheduleInterval, EverySeconds: 86400}}}}, "user")
			if err != nil {
				t.Fatal(err)
			}
			for _, c := range []struct {
				tool string
				args map[string]any
				asks map[domain.Preset]bool
			}{
				{"group_create", map[string]any{"name": "Team", "members": []string{"@ada", "@bob"}}, notAutonomous},
				{"group_update", map[string]any{"group": g.ID, "name": "Duo"}, notAutonomous},
				{"routine_create", map[string]any{"name": "New", "prompt": "Look", "schedule": map[string]any{"type": "interval", "everySeconds": 86400}}, onlyCareful},
				{"routine_update", map[string]any{"id": r.ID, "prompt": "Look twice"}, onlyCareful},
				{"bot_create", map[string]any{"name": "Kid", "role": "Helps", "instructions": "Help."}, onlyCareful},
				{"bot_update", map[string]any{"bot": "@ada", "role": "Cook"}, onlyCareful},
				{"page_write", map[string]any{"name": "plan", "title": "Plan", "content": "One"}, onlyCareful},
				{"page_update", map[string]any{"name": "plan", "edits": []map[string]string{{"find": "One", "replace": "Two"}}}, onlyCareful},
				{"skill_create", map[string]any{"name": "bake", "content": "---\nname: bake\ndescription: Bakes bread\n---\nBake."}, onlyCareful},
				{"routine_list", map[string]any{}, nil},
				{"groups_list", map[string]any{}, nil},
			} {
				cards, res := cardsFor(t, a, ctx, boss, c.tool, c.args, domain.DecisionAllowOnce)
				if (len(cards) == 1) != c.asks[level] || len(cards) > 1 {
					t.Errorf("%s: %d cards, want asked = %v", c.tool, len(cards), c.asks[level])
				}
				if res.IsError {
					t.Errorf("%s: %s", c.tool, text(res))
				}
			}
		})
	}
}

func TestGroupToolsFollowTheUser(t *testing.T) {
	t.Parallel()
	for _, level := range []domain.Preset{domain.PresetCareful, domain.PresetBalanced} {
		t.Run(string(level), func(t *testing.T) {
			t.Parallel()
			a, ctx := setup(t)
			mkBot(t, a, ctx, "Ada", domain.BotPermissions{})
			mkBot(t, a, ctx, "Bob", domain.BotPermissions{})
			boss := mkBotWith(t, a, ctx, "Boss", domain.BotPermissions{ManageBots: true}, level)
			team := func(name string) map[string]any {
				return map[string]any{"name": name, "members": []string{"@ada", "@bob"}}
			}
			groups := func() int {
				gs, err := a.Store.Groups(ctx)
				if err != nil {
					t.Fatal(err)
				}
				return len(gs)
			}
			cards, res := cardsFor(t, a, ctx, boss, "group_create", team("One"), domain.DecisionDeny)
			if len(cards) != 1 || !res.IsError || groups() != 0 {
				t.Fatalf("after a no: %d cards, %d groups, %q", len(cards), groups(), text(res))
			}
			if why := cards[0].Because; why == nil || strings.Contains(why.Text, "deleted") {
				t.Errorf("the card gives a wrong reason: %+v", why)
			}
			if cards, res = cardsFor(t, a, ctx, boss, "group_create", team("Two"), domain.DecisionAllowAlways); len(cards) != 1 || res.IsError || groups() != 1 {
				t.Fatalf("after “Always allow”: %d cards, %d groups, %q", len(cards), groups(), text(res))
			}
			if cards, res = cardsFor(t, a, ctx, boss, "group_create", team("Three"), domain.DecisionDeny); len(cards) != 0 || res.IsError || groups() != 2 {
				t.Fatalf("the saved rule does not count: %d cards, %d groups, %q", len(cards), groups(), text(res))
			}
		})
	}
	for _, level := range []domain.Preset{domain.PresetCareful, domain.PresetBalanced, domain.PresetAutonomous} {
		t.Run("deny rule, "+string(level), func(t *testing.T) {
			t.Parallel()
			a, ctx := setup(t)
			ada, bob := mkBot(t, a, ctx, "Ada", domain.BotPermissions{}), mkBot(t, a, ctx, "Bob", domain.BotPermissions{})
			boss := mkBotWith(t, a, ctx, "Boss", domain.BotPermissions{ManageBots: true}, level)
			g, err := a.Groups.Create(ctx, domain.GroupInput{Name: domain.Ptr("Pair"), MemberIDs: []string{ada.ID, bob.ID}})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := a.Approvals.CreateRule(ctx, domain.ApprovalRuleInput{Match: &domain.RuleMatch{Tool: "group_update"}, Action: domain.Ptr(domain.ActionDeny)}); err != nil {
				t.Fatal(err)
			}
			cards, res := cardsFor(t, a, ctx, boss, "group_update", map[string]any{"group": g.ID, "name": "Duo"}, domain.DecisionAllowOnce)
			if now, _ := a.Store.Group(ctx, g.ID); len(cards) != 0 || !res.IsError || now.Name != "Pair" {
				t.Errorf("%d cards, name %q, %q", len(cards), now.Name, text(res))
			}
		})
	}
}
