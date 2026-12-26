package acorntools_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"acorn/internal/app"
	"acorn/internal/approvals"
	"acorn/internal/approvals/approvalstest"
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
	ctx, cancel := context.WithCancel(context.Background())
	a, err := app.New(ctx, app.Options{DataDir: storetest.Dir(t), Sealer: store.NewDevSealer(),
		Factories: []runtime.Factory{&fakeruntime.Factory{}}})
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

// mkSecret stores a secret; bots nil = for every bot.
func mkSecret(t *testing.T, a *app.App, ctx context.Context, name, value string, bots []string) {
	t.Helper()
	now := domain.Now()
	if err := a.Store.CreateSecret(ctx, domain.Secret{ID: domain.NewID(), Name: name, Label: name, BotIDs: bots, CreatedAt: now, UpdatedAt: now}, value); err != nil {
		t.Fatal(err)
	}
}

// say sends a message of the user and waits for the end of the turn.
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

// userAsks makes every turn of a bot one in which the user said something.
func userAsks(a *app.App, b domain.Bot, said string) {
	approvalstest.Turn(a.Approvals, func(context.Context, string, string, string) approvals.TurnInfo {
		return approvals.TurnInfo{Session: domain.ChatSession(b.ID), UserSaid: []string{said}}
	})
}

// during runs a tool, hands its card to answer, and returns the result.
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
