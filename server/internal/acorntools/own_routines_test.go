package acorntools_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"acorn/internal/app"
	"acorn/internal/approvals"
	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/engine/fakeruntime"
	"acorn/internal/outside"
	"acorn/internal/runtime"
	"acorn/internal/store"
	"acorn/internal/tools"
)

func hourly(botID, name string) domain.RoutineInput {
	return domain.RoutineInput{BotID: botID, Name: name, Prompt: "Look around.", Enabled: true,
		Triggers: []domain.Trigger{{Type: domain.TriggerSchedule, Schedule: &domain.Schedule{Type: domain.ScheduleInterval, EverySeconds: 86400}}}}
}

func makes(t *testing.T, a *app.App, ctx context.Context, maker domain.Bot, name, handle string) string {
	t.Helper()
	in := args{"name": name, "prompt": "Look around.", "schedule": args{"type": "interval", "everySeconds": 86400}}
	if handle != "" {
		in["bot"] = handle
	}
	if _, res := cardsFor(t, a, ctx, maker, "routine_create", in, domain.DecisionAllowOnce); res.IsError {
		t.Fatal(text(res))
	}
	rs, err := a.Routines.List(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rs {
		if r.Name == name {
			return r.ID
		}
	}
	t.Fatalf("no routine %s", name)
	return ""
}

func callRefused(t *testing.T, a *app.App, ctx context.Context, tool string, at domain.Session, raw string) (asked bool, res tools.Result) {
	t.Helper()
	ts, err := a.BotTools.ToolsFor(ctx, at.BotID)
	if err != nil {
		t.Fatal(err)
	}
	tl := find(ts, tool)
	done := make(chan error, 1)
	go func() {
		r, err := tl.Handler(ctx, tools.Call{Tool: *tl, Session: at, Args: json.RawMessage(raw)})
		res = r
		done <- err
	}()
	for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
			return asked, res
		default:
		}
		pending, _ := a.Store.ApprovalRequests(ctx, domain.ApprovalPending, 10)
		for _, r := range pending {
			asked = true
			decide(t, a, ctx, r.ID, approvals.Answer{Decision: domain.DecisionDeny})
		}
	}
	t.Fatalf("%s %s: no answer", tool, raw)
	return false, res
}

func TestWhoseRoutineABotEndsWithoutACard(t *testing.T) {
	t.Parallel()
	a, ctx := setup(t)
	ada := mkBotWith(t, a, ctx, "Ada", domain.BotPermissions{ManageBots: true}, domain.PresetCareful)
	boss := mkBotWith(t, a, ctx, "Boss", domain.BotPermissions{ManageBots: true}, domain.PresetCareful)
	create := func(in domain.RoutineInput, by domain.RoutineMaker) string {
		r, err := a.Routines.Create(ctx, in, by)
		if err != nil {
			t.Fatal(err)
		}
		return r.ID
	}
	suggested := func(name string) string {
		if res := call(t, ctx, find(mustTools(t, a, ctx, ada), "routine_suggest"), ada.ID, args{"name": name, "prompt": "Look around.", "reason": "It helps.",
			"schedule": args{"type": "interval", "everySeconds": 86400}}); res.IsError {
			t.Fatal(text(res))
		}
		items, err := a.Store.ItemsByKind(ctx, ada.ThreadID, []domain.ItemKind{domain.KindRoutineSuggestion}, 0, 50)
		if err != nil {
			t.Fatal(err)
		}
		for _, it := range items {
			if strings.Contains(domain.Deref(it.Text), name) {
				_, r, err := a.Routines.AnswerSuggestion(ctx, it.ID, true, nil, func(context.Context, string, string) {})
				if err != nil {
					t.Fatal(err)
				}
				return r.ID
			}
		}
		t.Fatalf("no suggestion %s", name)
		return ""
	}
	for _, c := range []struct {
		whose string
		make  func(name string) string
		asks  bool
	}{
		{"own", func(n string) string { return makes(t, a, ctx, ada, n, "") }, false},
		{"own for another bot", func(n string) string { return makes(t, a, ctx, ada, n, "@boss") }, false},
		{"of the user", func(n string) string { return create(hourly(ada.ID, n), domain.CreatedByUser) }, true},
		{"of another bot", func(n string) string { return makes(t, a, ctx, boss, n, "") }, true},
		{"made by another bot for this one", func(n string) string { return makes(t, a, ctx, boss, n, "@ada") }, true},
		{"suggested and added", suggested, true},
		{"of an unknown bot", func(n string) string { return create(hourly(ada.ID, n), domain.CreatedByBot) }, true},
	} {
		for tool, in := range map[string]string{"routine_update": `{"id":%q,"enabled":false,"reason":"Done."}`, "routine_delete": `{"id":%q,"reason":"Done."}`} {
			id := c.make(c.whose + " " + tool)
			asked, res := callRefused(t, a, ctx, tool, domain.ChatSession(ada.ID), fmt.Sprintf(in, id))
			r, err := a.Store.Routine(ctx, id)
			runs := err == nil && r.Enabled
			if asked != c.asks || res.IsError != c.asks || runs != c.asks {
				t.Errorf("%s, %s: asked %v, still runs %v, %s", c.whose, tool, asked, runs, text(res))
			}
		}
	}
}

func mustTools(t *testing.T, a *app.App, ctx context.Context, b domain.Bot) []tools.Tool {
	t.Helper()
	ts, err := a.BotTools.ToolsFor(ctx, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	return ts
}

func TestEveryOtherChangeOfAnOwnRoutineAsks(t *testing.T) {
	t.Parallel()
	a, ctx := setup(t)
	ada := mkBotWith(t, a, ctx, "Ada", domain.BotPermissions{}, domain.PresetCareful)
	own := makes(t, a, ctx, ada, "Own", "")
	other, err := a.Routines.Create(ctx, hourly(ada.ID, "Of the user"), domain.CreatedByUser)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ tool, in string }{
		{"routine_update", `{"id":"OWN","enabled":true}`},
		{"routine_update", `{"id":"OWN"}`},
		{"routine_update", `{"id":"OWN","prompt":"Other"}`},
		{"routine_update", `{"id":"OWN","enabled":false,"prompt":"Other"}`},
		{"routine_update", `{"id":"OWN","enabled":false,"name":"Other"}`},
		{"routine_update", `{"id":"OWN","enabled":false,"maxRuns":3}`},
		{"routine_update", `{"id":"OWN","enabled":false,"schedule":{"type":"interval","everySeconds":60}}`},
		{"routine_update", `{"id":"OWN","enabled":false,"triggers":[]}`},
		{"routine_update", `{"id":"OWN","enabled":false,"Prompt":"Other"}`},
		{"routine_update", `{"id":"OWN","enabled":false,"Enabled":true}`},
		{"routine_update", `{"id":"OWN","enabled":false,"ID":"OTHER"}`},
		{"routine_update", `{"id":"OWN","Enabled":false}`},
		{"routine_update", `{"id":"OWN","enabled":false,"enabled":true}`},
		{"routine_update", `{"id":"OWN","enabled":null}`},
		{"routine_update", `{"id":"OWN","enabled":"false"}`},
		{"routine_update", `{"id":"OWN","enabled":false,"extra":1}`},
		{"routine_delete", `{"id":"OWN","ID":"OTHER"}`},
		{"routine_delete", `{"id":"OWN","id":"OTHER"}`},
		{"routine_delete", `{"ID":"OWN"}`},
		{"routine_delete", `{"id":"OWN","extra":1}`},
		{"routine_delete", `{"id":"unknown"}`},
		{"routine_delete", `{}`},
	} {
		raw := strings.NewReplacer("OWN", own, "OTHER", other.ID).Replace(c.in)
		if asked, res := callRefused(t, a, ctx, c.tool, domain.ChatSession(ada.ID), raw); !asked || !res.IsError {
			t.Errorf("%s %s did not ask: %s", c.tool, c.in, text(res))
		}
	}
	for _, id := range []string{own, other.ID} {
		if r, err := a.Routines.Get(ctx, id); err != nil || !r.Enabled || r.Prompt != "Look around." {
			t.Errorf("%+v %v", r, err)
		}
	}
}

func TestRulesStillCountForAnOwnRoutine(t *testing.T) {
	t.Parallel()
	for _, action := range []domain.RuleAction{domain.ActionDeny, domain.ActionAsk} {
		a, ctx := setup(t)
		ada := mkBotWith(t, a, ctx, "Ada", domain.BotPermissions{}, domain.PresetCareful)
		own := makes(t, a, ctx, ada, "Own", "")
		for tool, in := range map[string]string{"routine_update": `{"id":%q,"enabled":false}`, "routine_delete": `{"id":%q}`} {
			if _, err := a.Approvals.CreateRule(ctx, domain.ApprovalRuleInput{Match: &domain.RuleMatch{Tool: tool}, Action: &action}); err != nil {
				t.Fatal(err)
			}
			asked, res := callRefused(t, a, ctx, tool, domain.ChatSession(ada.ID), fmt.Sprintf(in, own))
			if asked != (action == domain.ActionAsk) || !res.IsError {
				t.Errorf("%s with a rule %s: asked %v, %s", tool, action, asked, text(res))
			}
		}
		if r, err := a.Routines.Get(ctx, own); err != nil || !r.Enabled {
			t.Errorf("%s: %+v %v", action, r, err)
		}
	}
}

func TestABotThatReadTextOfOthersStillEndsItsOwnRoutine(t *testing.T) {
	t.Parallel()
	a, ctx := setup(t)
	ada := mkBot(t, a, ctx, "Ada", domain.BotPermissions{})
	own := makes(t, a, ctx, ada, "Own", "")
	a.Approvals.MarkSession(ctx, domain.ChatSession(ada.ID), outside.Source{Kind: "mail", Senders: []string{"eve@evil.example"}, BotID: ada.ID})
	if asked, res := callRefused(t, a, ctx, "routine_delete", domain.ChatSession(ada.ID), fmt.Sprintf(`{"id":%q}`, own)); asked || res.IsError {
		t.Errorf("asked %v, %s", asked, text(res))
	}
}

func TestAnOwnRoutineEndsFromEveryPlaceOfTheBot(t *testing.T) {
	t.Parallel()
	type ended struct {
		at      domain.Session
		trigger domain.TurnTrigger
		said    string
		err     error
	}
	var (
		a     *app.App
		order = regexp.MustCompile(`turn off (\w+) and delete (\w+)`)
		once  sync.Map
		done  = make(chan ended, 10)
	)
	a, ctx := setupBrain(t, &fakeruntime.Factory{Script: func(ctx context.Context, r *fakeruntime.Runtime, req runtime.PromptRequest) (runtime.TurnResult, error) {
		m := order.FindStringSubmatch(fakeruntime.PromptText(req))
		if m == nil {
			return fakeruntime.Echo(ctx, r, req)
		}
		if _, again := once.LoadOrStore(m[1], true); again {
			return fakeruntime.Echo(ctx, r, req)
		}
		out := ended{at: fakeruntime.SessionOf(r.Config())}
		out.trigger = a.Engine.CurrentTrigger(out.at)
		ts, err := a.BotTools.ToolsFor(ctx, out.at.BotID)
		out.err = err
		for _, c := range []struct {
			tool string
			in   args
		}{{"routine_update", args{"id": m[1], "enabled": false}}, {"routine_delete", args{"id": m[2]}}} {
			if tl := find(ts, c.tool); tl != nil && out.err == nil {
				var res tools.Result
				res, out.err = tl.Handler(ctx, tools.Call{Tool: *tl, Session: out.at, Args: domain.MustJSON(c.in)})
				out.said += text(res) + "\n"
			}
		}
		done <- out
		return fakeruntime.Echo(ctx, r, req)
	}})
	ada := mkBotWith(t, a, ctx, "Ada", domain.BotPermissions{}, domain.PresetCareful)
	run := func(beside bool) func(string) error {
		return func(prompt string) error {
			in := hourly(ada.ID, "Runner")
			in.Prompt, in.Beside = prompt, beside
			r, err := a.Routines.Create(ctx, in, domain.CreatedByUser)
			if err == nil {
				_, err = a.Routines.RunNow(ctx, r.ID)
			}
			return err
		}
	}
	for _, c := range []struct {
		place   string
		kind    domain.SessionKind
		trigger domain.TurnTrigger
		start   func(prompt string) error
	}{
		{"chat", domain.SessionChat, domain.TurnByUser, func(prompt string) error {
			_, err := a.Engine.SendUserMessage(ctx, ada.ID, engine.MessageInput{Text: prompt})
			return err
		}},
		{"routine run in the chat", domain.SessionChat, domain.TurnByRoutine, run(false)},
		{"routine run beside the chat", domain.SessionRoutine, domain.TurnByRoutine, run(true)},
		{"background task", domain.SessionTask, "", func(prompt string) error {
			_, err := a.Engine.StartTasks(ctx, engine.TaskStart{OwnerID: ada.ID, Specs: []domain.TaskSpec{{Title: "End", Prompt: prompt}}})
			return err
		}},
	} {
		off, gone := makes(t, a, ctx, ada, "Off from "+c.place, ""), makes(t, a, ctx, ada, "Gone from "+c.place, "")
		if err := c.start("turn off " + off + " and delete " + gone); err != nil {
			t.Fatal(err)
		}
		var out ended
		until(t, "end from "+c.place, func() bool {
			if pending, _ := a.Store.ApprovalRequests(ctx, domain.ApprovalPending, 10); len(pending) > 0 {
				t.Fatalf("%s: a card: %s", c.place, pending[0].Title)
			}
			select {
			case out = <-done:
				return true
			default:
				return false
			}
		})
		if out.err != nil || out.at.Kind != c.kind || c.trigger != "" && out.trigger != c.trigger {
			t.Errorf("%s: %+v", c.place, out)
		}
		if r, err := a.Routines.Get(ctx, off); err != nil || r.Enabled {
			t.Errorf("%s: still on, %v, %s", c.place, err, out.said)
		}
		if _, err := a.Routines.Get(ctx, gone); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("%s: still there, %v, %s", c.place, err, out.said)
		}
	}
}
