package acorntools_test

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"acorn/internal/domain"
	"acorn/internal/store"
	"acorn/internal/tools"
)

// Only a front session has tools for the work that runs in the chat.
func TestWorkTools(t *testing.T) {
	t.Parallel()
	a, ctx := setup(t)
	ada := mkBot(t, a, ctx, "Ada", domain.BotPermissions{})
	has := func(ctx context.Context) bool {
		ts, err := a.BotTools.ToolsFor(ctx, ada.ID)
		if err != nil {
			t.Fatal(err)
		}
		return slices.ContainsFunc(ts, func(x tools.Tool) bool { return x.Name == "work_read" })
	}
	c := tools.Call{Session: domain.FrontSession(ada.ID, 1), Args: json.RawMessage("{}")}
	front, side := tools.WithCall(ctx, c), tools.WithCall(ctx, tools.Call{Session: domain.SideSession(ada.ID, "some-side-chat")})
	if has(ctx) || has(side) || !has(front) {
		t.Fatal("work tools in the wrong session")
	}
	ts, _ := a.BotTools.ToolsFor(front, ada.ID)
	if res, err := find(ts, "work_read").Handler(front, c); err != nil || !strings.Contains(text(res), "Nothing else runs") {
		t.Fatalf("work_read: %v %v", res, err)
	}
	if res, err := find(ts, "work_stop").Handler(front, c); err != nil || !strings.Contains(text(res), "has ended") {
		t.Fatalf("work_stop: %v %v", res, err)
	}
}

func TestTaskTools(t *testing.T) {
	t.Parallel()
	a, ctx := setup(t)
	ada := mkBot(t, a, ctx, "Ada", domain.BotPermissions{Shell: true, MessageBots: true})
	bob := mkBot(t, a, ctx, "Bob", domain.BotPermissions{})
	ts, _ := a.BotTools.ToolsFor(ctx, ada.ID)
	bts, _ := a.BotTools.ToolsFor(ctx, bob.ID)

	// Commands and other bots are offered only to a bot that may use them.
	schema := func(l []tools.Tool) string { b, _ := json.Marshal(find(l, "task_start").InputSchema); return string(b) }
	if s := schema(ts); !strings.Contains(s, `"command"`) || !strings.Contains(s, `"bot"`) {
		t.Fatalf("ada's schema %s", s)
	}
	if s := schema(bts); strings.Contains(s, `"command"`) || strings.Contains(s, `"bot"`) {
		t.Fatalf("bob's schema %s", s)
	}

	// callErr returns what the model reads, as a result or as an error.
	callErr := func(l []tools.Tool, name string, c tools.Call, args any) string {
		c.Args, _ = json.Marshal(args)
		res, err := find(l, name).Handler(ctx, c)
		if err != nil {
			return err.Error()
		}
		return text(res)
	}
	me := tools.Call{Session: domain.ChatSession(ada.ID)}
	start := func(specs ...map[string]any) string {
		return callErr(ts, "task_start", me, map[string]any{"tasks": specs})
	}
	if out := start(); !strings.Contains(out, "at least one") {
		t.Fatalf("empty: %s", out)
	}
	if out := start(map[string]any{"title": "x", "prompt": "x", "bot": "@nobody"}); !strings.Contains(out, "no bot @nobody") {
		t.Fatalf("unknown bot: %s", out)
	}
	if out := callErr(bts, "task_start", tools.Call{Session: domain.ChatSession(bob.ID)}, map[string]any{"tasks": []any{map[string]any{"title": "x", "command": "id"}}}); !strings.Contains(out, "may not use the shell") {
		t.Fatalf("bob ran a command: %s", out)
	}
	if out := start(map[string]any{"title": "Compare trains", "prompt": "compare"}); !strings.Contains(out, "Compare trains") || !strings.Contains(out, "new message") {
		t.Fatalf("start: %s", out)
	}
	all, err := a.Store.Tasks(ctx, store.TaskFilter{OwnerID: ada.ID})
	if err != nil || len(all) != 1 {
		t.Fatalf("tasks %d %v", len(all), err)
	}
	id := all[0].ID
	until(t, "end of the task", func() bool {
		cur, _ := a.Store.Task(ctx, id)
		return cur.Ended()
	})

	if out := callErr(ts, "task_list", me, map[string]any{}); !strings.Contains(out, "Compare trains") {
		t.Fatalf("list: %s", out)
	}
	if out := callErr(ts, "task_read", me, map[string]any{"id": id}); !strings.Contains(out, `"prompt": "compare"`) {
		t.Fatalf("read: %s", out)
	}
	if out := callErr(ts, "task_stop", me, map[string]any{"id": id}); !strings.Contains(out, "had ended already") {
		t.Fatalf("stop: %s", out)
	}
	if out := callErr(ts, "task_stop", me, map[string]any{}); !strings.Contains(out, "Give id") {
		t.Fatalf("stop nothing: %s", out)
	}

	// The names agents guess before they have seen the schema work too.
	if out := callErr(ts, "task_read", me, map[string]any{"taskId": id}); !strings.Contains(out, "Compare trains") {
		t.Fatalf("read by taskId: %s", out)
	}
	if out := callErr(ts, "task_message", me, map[string]any{"taskId": id, "message": "and buses"}); !strings.Contains(out, "has your message") {
		t.Fatalf("message by taskId: %s", out)
	}

	// One task without the list around it, as agents guess it.
	if out := callErr(ts, "task_start", me, map[string]any{"title": "Alone", "prompt": "x"}); !strings.Contains(out, "Alone") {
		t.Fatalf("one task: %s", out)
	}
	// Its own tasks out of the chat bring the chat along; not those for another bot, or when it says so.
	start(map[string]any{"title": "Bare", "prompt": "x", "context": "none"}, map[string]any{"title": "Given", "prompt": "x", "bot": "@bob"})
	all, _ = a.Store.Tasks(ctx, store.TaskFilter{OwnerID: ada.ID})
	for _, x := range all {
		if want := x.Title == "Compare trains" || x.Title == "Alone"; x.WithChat != want {
			t.Errorf("%s: withChat %v", x.Title, x.WithChat)
		}
	}

	// Another bot sees nothing of it.
	him := tools.Call{Session: domain.ChatSession(bob.ID)}
	if out := callErr(bts, "task_list", him, map[string]any{}); strings.Contains(out, "Compare") {
		t.Fatalf("bob's list: %s", out)
	}
	for _, name := range []string{"task_read", "task_message", "task_stop"} {
		if out := callErr(bts, name, him, map[string]any{"id": id, "text": "hi"}); strings.Contains(out, "Compare") || strings.Contains(out, "has your message") {
			t.Fatalf("bob used %s: %s", name, out)
		}
	}
	// A task cannot start or steer tasks.
	inside := tools.Call{Session: domain.TaskSession(ada.ID, id)}
	for name, args := range map[string]any{
		"task_start":   map[string]any{"tasks": []any{map[string]any{"title": "x", "prompt": "x"}}},
		"task_message": map[string]any{"id": id, "text": "hi"},
		"task_stop":    map[string]any{"all": true},
	} {
		if out := callErr(ts, name, inside, args); !strings.Contains(out, "in a background task yourself") {
			t.Fatalf("%s in a task: %s", name, out)
		}
	}
}
