package app

import (
	"context"
	"testing"
	"time"

	"acorn/internal/domain"
	"acorn/internal/engine/fakeruntime"
	"acorn/internal/gateway"
	"acorn/internal/runtime"
	"acorn/internal/store"
)

func signInApp(t *testing.T, script fakeruntime.Script) (*App, *connectionService, domain.Bot, *fakeruntime.Factory) {
	t.Helper()
	ctx := context.Background()
	fake := &fakeruntime.Factory{Kind: "acp", AgentID: "fake", Script: script}
	a, err := New(ctx, Options{DataDir: t.TempDir(), Sealer: store.NewDevSealer(), Factories: []runtime.Factory{fake}})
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
	c := &connectionService{st: a.Store, bus: a.Bus, eng: a.Engine,
		signIns: &signIns{st: a.Store, writer: a.Writer, notify: a.Notify, rout: a.Routines, eng: a.Engine}}
	return a, c, bot, fake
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

func signInCard(t *testing.T, a *App, b domain.Bot) (domain.Item, domain.SignInData) {
	t.Helper()
	items, err := a.Store.ItemsByKind(context.Background(), b.ThreadID, []string{domain.KindSignIn}, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) == 0 {
		return domain.Item{}, domain.SignInData{}
	}
	it := items[len(items)-1]
	return it, signInData(it)
}

func TestSignInCard(t *testing.T) {
	ctx := context.Background()
	a, c, b, _ := signInApp(t, nil)
	req := gateway.SignInRequest{BotID: b.ID, ConnectionID: "c1", ConnectionName: "Mail"}
	type answer struct {
		ok  bool
		why string
	}
	ask := func() chan answer {
		ch := make(chan answer, 1)
		go func() { ok, why := c.signIns.ask(ctx, req); ch <- answer{ok, why} }()
		return ch
	}
	waits := func(n int) func() bool {
		return func() bool {
			c.signIns.mu.Lock()
			defer c.signIns.mu.Unlock()
			total := 0
			for _, l := range c.signIns.waiting {
				total += len(l)
			}
			return total == n
		}
	}

	// Two calls share one card; the sign-in lets both go on.
	one, two := ask(), ask()
	eventually(t, "two waiting calls", waits(2))
	it, d := signInCard(t, a, b)
	if it.Status != domain.ItemQueued || d.State != domain.SignInWaiting || d.ConnectionName != "Mail" {
		t.Fatalf("card %s %+v", it.Status, d)
	}
	c.signIns.signedIn("other")
	c.signIns.signedIn("c1")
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

// After the wait the bot goes on without the connection; a later sign-in
// starts the work again: the chat with a notice, a routine with a new run.
// This also works after a restart of the server.
func TestLateSignInStartsAgain(t *testing.T) {
	old := signInWait
	signInWait = 50 * time.Millisecond
	defer func() { signInWait = old }()
	ctx := context.Background()
	var c *connectionService
	reasons := make(chan string, 4)
	first := true
	a, cs, b, fake := signInApp(t, func(ctx context.Context, r *fakeruntime.Runtime, req runtime.PromptRequest) (runtime.TurnResult, error) {
		if first {
			first = false
			ok, why := c.signIns.ask(ctx, gateway.SignInRequest{BotID: r.Config().BotID, ConnectionID: "c1", ConnectionName: "Mail"})
			if ok {
				why = "ok"
			}
			reasons <- why
		}
		return runtime.TurnResult{StopReason: runtime.StopEndTurn, FinalText: "done"}, nil
	})
	c = cs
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
	c.signIns = &signIns{st: a.Store, writer: a.Writer, notify: a.Notify, rout: a.Routines, eng: a.Engine}
	c.signIns.signedIn("c1")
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
