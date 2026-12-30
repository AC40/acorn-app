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
	"acorn/internal/engine"
	"acorn/internal/engine/fakeruntime"
	"acorn/internal/runtime"
	"acorn/internal/store"
	"acorn/internal/store/storetest"
	"acorn/internal/tools"
)

func setup(t *testing.T) (*app.App, context.Context) {
	t.Helper()
	return setupBrain(t, &fakeruntime.Factory{})
}

func setupBrain(t *testing.T, brain *fakeruntime.Factory) (*app.App, context.Context) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	a, err := app.New(ctx, app.Options{DataDir: storetest.Dir(t), Sealer: store.NewDevSealer(),
		Factories: []runtime.Factory{brain}})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cancel(); a.Engine.Stop(); a.Close() })
	return a, ctx
}

func mkBot(t *testing.T, a *app.App, ctx context.Context, name string, p domain.BotPermissions) domain.Bot {
	t.Helper()
	return mkBotWith(t, a, ctx, name, p, domain.PresetBalanced)
}

func mkBotWith(t *testing.T, a *app.App, ctx context.Context, name string, p domain.BotPermissions, preset domain.Preset) domain.Bot {
	t.Helper()
	b, err := a.Bots.Create(ctx, domain.BotInput{Name: &name, Brain: &domain.Brain{Kind: "acp", AgentID: "fake", Model: "big"}, Permissions: &p, ApprovalPreset: &preset})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func find(ts []tools.Tool, name string) *tools.Tool {
	for i := range ts {
		if ts[i].Name == name {
			return &ts[i]
		}
	}
	return nil
}

func call(t *testing.T, ctx context.Context, tl *tools.Tool, botID string, args any) tools.Result {
	t.Helper()
	if tl == nil {
		t.Fatal("tool missing")
	}
	raw, _ := json.Marshal(args)
	res, err := tl.Handler(ctx, tools.Call{Session: domain.ChatSession(botID), Args: raw})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func text(r tools.Result) string {
	var b strings.Builder
	for _, c := range r.Content {
		b.WriteString(c.Text)
	}
	return b.String()
}

func toolCall(botID string, args any) tools.Call {
	raw, _ := json.Marshal(args)
	return tools.Call{Session: domain.ChatSession(botID), Args: raw}
}

func mkSecret(t *testing.T, a *app.App, ctx context.Context, name, value string, bots []string) {
	t.Helper()
	now := domain.Now()
	if err := a.Store.CreateSecret(ctx, domain.Secret{ID: domain.NewID(), Name: name, Label: name, BotIDs: bots, CreatedAt: now, UpdatedAt: now}, value); err != nil {
		t.Fatal(err)
	}
}

func say(t *testing.T, a *app.App, ctx context.Context, b domain.Bot, s string) domain.Item {
	t.Helper()
	it, err := a.Engine.SendUserMessage(ctx, b.ID, engine.MessageInput{Text: s})
	if err != nil {
		t.Fatal(err)
	}
	until(t, "turn", func() bool {
		items, _, _ := a.Store.ListItems(ctx, b.ThreadID, 0, 0, 200)
		n := len(items)
		return n > 0 && items[n-1].Kind == domain.KindTurnSummary && items[n-1].Seq > it.Seq
	})
	return it
}

func until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(30 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("no " + what)
		}
	}
}

func during(t *testing.T, a *app.App, ctx context.Context, bot domain.Bot, tool string, args any, answer func(domain.ApprovalRequest)) tools.Result {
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
			t.Fatalf("%s did not ask: %q %v", tool, text(o.r), o.err)
		default:
		}
		if ps, _ := a.Store.ApprovalRequests(ctx, domain.ApprovalPending, 10); len(ps) == 1 {
			answer(ps[0])
			o := <-ch
			if o.err != nil {
				t.Fatal(o.err)
			}
			return o.r
		}
	}
	t.Fatalf("%s: no card", tool)
	return tools.Result{}
}

func decide(t *testing.T, a *app.App, ctx context.Context, id string, in approvals.Answer) {
	t.Helper()
	if _, err := a.Approvals.DecideWith(ctx, id, in, "test"); err != nil {
		t.Fatal(err)
	}
}

func change(r domain.ApprovalRequest, label string) (c domain.ApprovalChange) {
	for _, x := range r.Changes {
		if x.Label == label {
			c = x
		}
	}
	return c
}

type args = map[string]any

func sameAnswer(t *testing.T, ctx context.Context, ts []tools.Tool, botID, tool string, a args, old string, b args) string {
	t.Helper()
	if tl := find(ts, old); tl == nil || !tl.Unlisted && old != tool {
		t.Errorf("%s is gone or still shown", old)
	}
	got, want := call(t, ctx, find(ts, tool), botID, a), call(t, ctx, find(ts, old), botID, b)
	if text(got) != text(want) || got.IsError != want.IsError {
		t.Errorf("%s %v answers\n%s\nbut %s %v\n%s", tool, a, text(got), old, b, text(want))
	}
	return text(got)
}
