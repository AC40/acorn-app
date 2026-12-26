package connections_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"testing"
	"time"

	"acorn/internal/app"
	"acorn/internal/connections"
	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/engine/fakeruntime"
	"acorn/internal/features"
	"acorn/internal/gateway"
	"acorn/internal/runtime"
	"acorn/internal/store"
)

func signInApp(t *testing.T, script fakeruntime.Script) (*app.App, *connections.Service, domain.Bot, *fakeruntime.Factory) {
	t.Helper()
	ctx := context.Background()
	fake := &fakeruntime.Factory{Kind: "acp", AgentID: "fake", Script: script}
	a, err := app.New(ctx, app.Options{DataDir: t.TempDir(), Sealer: store.NewDevSealer(), Factories: []runtime.Factory{fake}})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Engine.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Engine.Stop(); a.Close() })
	bot, err := a.Bots.Create(ctx, domain.BotInput{Name: domain.Ptr("Ann"), Brain: &domain.Brain{Kind: "acp", AgentID: "fake"}})
	if err != nil {
		t.Fatal(err)
	}
	return a, service(t, a), bot, fake
}

// service is the one of a server that has just started.
func service(t *testing.T, a *app.App) *connections.Service {
	t.Helper()
	c, err := connections.New(context.Background(), connections.Deps{Store: a.Store, Bus: a.Bus, Tokens: a.Tokens, Approvals: a.Approvals,
		Engine: a.Engine, Writer: a.Writer, Notify: a.Notify, Routines: a.Routines, Log: slog.New(slog.DiscardHandler)}, gateway.Options{})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for range 500 {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func signInCard(t *testing.T, a *app.App, b domain.Bot) (domain.Item, domain.SignInData) {
	t.Helper()
	items, err := a.Store.ItemsByKind(context.Background(), b.ThreadID, []domain.ItemKind{domain.KindSignIn}, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) == 0 {
		return domain.Item{}, domain.SignInData{}
	}
	it := items[len(items)-1]
	var d domain.SignInData
	if err := json.Unmarshal(it.Data, &d); err != nil {
		t.Fatal(err)
	}
	return it, d
}

func TestSignInCard(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	a, c, b, _ := signInApp(t, nil)
	req := gateway.SignInRequest{Session: domain.ChatSession(b.ID), ConnectionID: "c1", ConnectionName: "Mail"}
	type answer struct {
		ok  bool
		why string
	}
	ask := func() chan answer {
		ch := make(chan answer, 1)
		go func() { ok, why := c.SignIn(ctx, req); ch <- answer{ok, why} }()
		return ch
	}
	waits := func(n int) func() bool { return func() bool { return c.Waiting() == n } }

	// Two calls share one card; the sign-in lets both go on.
	one, two := ask(), ask()
	eventually(t, "two waiting calls", waits(2))
	it, d := signInCard(t, a, b)
	if it.Status != domain.ItemQueued || d.State != domain.SignInWaiting || d.ConnectionName != "Mail" {
		t.Fatalf("card %s %+v", it.Status, d)
	}
	c.SignedIn("other")
	c.SignedIn("c1")
	if r := <-one; !r.ok {
		t.Fatal(r.why)
	}
	if r := <-two; !r.ok {
		t.Fatal(r.why)
	}
	if it, d := signInCard(t, a, b); it.Status != domain.ItemDone || d.State != domain.SignInDone || d.Resumed {
		t.Fatalf("after %s %+v", it.Status, d)
	}

	// "Not now" ends the wait.
	three := ask()
	eventually(t, "a waiting call", waits(1))
	it, _ = signInCard(t, a, b)
	if _, err := c.DismissSignIn(ctx, it.ID); err != nil {
		t.Fatal(err)
	}
	if r := <-three; r.ok || r.why == "" {
		t.Fatalf("answer %+v", r)
	}
	if _, d := signInCard(t, a, b); d.State != domain.SignInDismissed {
		t.Fatalf("state %s", d.State)
	}
	if _, err := c.DismissSignIn(ctx, "nope"); err == nil {
		t.Fatal("dismissed nothing")
	}
}

// A call that waits for a sign-in ends with its turn, also when nobody cancels it.
func TestSignInWaitEndsWithTheTurn(t *testing.T) {
	t.Parallel()
	var c *connections.Service
	reasons, ended := make(chan string, 1), make(chan struct{})
	_, cs, b, _ := signInApp(t, func(_ context.Context, r *fakeruntime.Runtime, _ runtime.PromptRequest) (runtime.TurnResult, error) {
		go func() {
			_, why := c.SignIn(context.Background(), gateway.SignInRequest{Session: domain.ChatSession(r.Config().BotID), ConnectionID: "c1", ConnectionName: "Mail"})
			reasons <- why
		}()
		eventually(t, "a waiting call", func() bool { return c.Waiting() == 1 })
		select {
		case why := <-reasons:
			t.Errorf("the call ended before the turn: %s", why)
		default:
		}
		close(ended)
		return runtime.TurnResult{StopReason: runtime.StopEndTurn, FinalText: "done"}, nil
	})
	c = cs
	if _, err := c.Engine.SendUserMessage(t.Context(), b.ID, engine.MessageInput{Text: "Read my mail"}); err != nil {
		t.Fatal(err)
	}
	<-ended
	select {
	case why := <-reasons:
		if why != "The turn was stopped." || c.Waiting() != 0 {
			t.Errorf("%q, %d calls still wait", why, c.Waiting())
		}
	case <-time.After(10 * time.Second):
		t.Error("the call still waits after its turn")
	}
}

// After the wait the bot goes on without the connection; a later sign-in
// starts the work again: the chat with a notice, a routine with a new run.
// This also works after a restart of the server.
func TestLateSignInStartsAgain(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	var c *connections.Service
	reasons := make(chan string, 4)
	first := true
	a, cs, b, fake := signInApp(t, func(ctx context.Context, r *fakeruntime.Runtime, req runtime.PromptRequest) (runtime.TurnResult, error) {
		if first {
			first = false
			ok, why := c.SignIn(ctx, gateway.SignInRequest{Session: domain.ChatSession(r.Config().BotID), ConnectionID: "c1", ConnectionName: "Mail"})
			if ok {
				why = "ok"
			}
			reasons <- why
		}
		return runtime.TurnResult{StopReason: runtime.StopEndTurn, FinalText: "done"}, nil
	})
	c = cs
	c.WaitForSignIn(50 * time.Millisecond)
	r, err := a.Routines.Create(ctx, domain.RoutineInput{BotID: b.ID, Name: "Inbox", Prompt: "Read the mail.", Enabled: true,
		Triggers: []domain.Trigger{{Type: domain.TriggerWebhook}}}, "user")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Routines.RunNow(ctx, r.ID); err != nil {
		t.Fatal(err)
	}
	if why := <-reasons; why == "ok" || why == "" {
		t.Fatalf("reason %q", why)
	}
	eventually(t, "run finished", func() bool { x, _ := a.Routines.Get(ctx, r.ID); return !x.Running })
	_, d := signInCard(t, a, b)
	if !d.Paused || d.RoutineID != r.ID || d.RoutineName != "Inbox" {
		t.Fatalf("card %+v", d)
	}
	ns, _ := a.Store.Notifications(ctx, 10)
	found := false
	for _, n := range ns {
		found = found || n.Title == "Sign in to Mail again"
	}
	if !found {
		t.Fatalf("no notification: %+v", ns)
	}
	// A new process: nothing in memory.
	c = service(t, a)
	c.SignedIn("c1")
	eventually(t, "second run", func() bool {
		runs, _ := a.Routines.Runs(ctx, r.ID)
		return len(runs) == 2 && runs[0].Status == domain.RunOK
	})
	if _, d := signInCard(t, a, b); d.State != domain.SignInDone || !d.Resumed {
		t.Fatalf("card %+v", d)
	}
	if n := len(fake.Last().Prompts()); n != 2 {
		t.Fatalf("%d prompts", n)
	}
}

// A card says that the work goes on only when it does. Else the user hears it.
func TestLateSignInThatStartsNothing(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	a, _, b, _ := signInApp(t, nil)
	r, err := a.Routines.Create(ctx, domain.RoutineInput{BotID: b.ID, Name: "Inbox", Prompt: "Read the mail.", Enabled: true,
		Triggers: []domain.Trigger{{Type: domain.TriggerWebhook}}}, "user")
	if err != nil {
		t.Fatal(err)
	}
	it := domain.Item{ThreadID: b.ThreadID, Kind: domain.KindSignIn, Author: domain.Author{Type: domain.AuthorBot, ID: &b.ID}, Status: domain.ItemQueued,
		Data: domain.MustJSON(domain.SignInData{ConnectionID: "c1", ConnectionName: "Mail", State: domain.SignInWaiting, Paused: true, RoutineID: r.ID, RoutineName: r.Name})}
	if err := a.Writer.Create(ctx, &it); err != nil {
		t.Fatal(err)
	}
	if _, err := features.Set(ctx, a.Store, a.Bus, map[string]bool{features.Routines: false}, func(string, bool) {}); err != nil {
		t.Fatal(err)
	}
	service(t, a).SignedIn("c1")
	if it, d := signInCard(t, a, b); it.Status != domain.ItemDone || d.State != domain.SignInDone || d.Resumed {
		t.Errorf("card %s %+v", it.Status, d)
	}
	ns, err := a.Store.Notifications(ctx, 10)
	if err != nil || len(ns) != 1 || ns[0].Body != "Inbox could not start again by itself." {
		t.Errorf("notifications %+v %v", ns, err)
	}
}
