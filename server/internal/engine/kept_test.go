package engine_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/engine/fakeruntime"
	"acorn/internal/outside"
	"acorn/internal/runtime"
)

type kept struct {
	lost     error // it cannot read what a run needs
	turn     string
	reported []string
	mu       sync.Mutex
	answered []string
}

func (*kept) ChatNews(_ context.Context, _ string, fresh bool) (string, []outside.Source) {
	return "[News, fresh: " + fmt.Sprint(fresh) + "]\n\n", nil
}

func (*kept) SessionPrompt(context.Context, string) string { return "The work of a kept run." }
func (k *kept) Reported(_ context.Context, _ string, _ domain.Routine, text string) string {
	k.reported = append(k.reported, text)
	return text + " Is it over?"
}

func (k *kept) Answered(_ context.Context, _, text string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.answered = append(k.answered, text)
}

func (k *kept) RunContext(_ context.Context, _ domain.Bot, r domain.Routine, turnID string) (string, error) {
	k.turn = turnID
	return "What Acorn knows for " + r.Name + ".\n\n", k.lost
}

// A routine that Acorn keeps runs with a short prompt and without the
// agent's own tools; its words are for nobody, and it asks nobody.
func TestKeptRun(t *testing.T) {
	t.Parallel()
	sk, k := &sink{}, &kept{}
	var decision runtime.PermissionDecision
	script := func(ctx context.Context, r *fakeruntime.Runtime, req runtime.PromptRequest) (runtime.TurnResult, error) {
		if r.Config().Lean {
			decision = r.Host().RequestPermission(ctx, runtime.PermissionRequest{ToolCall: runtime.ToolCall{ID: "t", Title: "rm", Kind: "delete"},
				Options: []runtime.PermissionOption{{ID: "y", Kind: "allow_once"}, {ID: "n", Kind: "reject_once"}}})
		}
		r.Host().Emit(runtime.TextDelta{Channel: "message", Text: "I have noted it."})
		return runtime.TurnResult{StopReason: runtime.StopEndTurn}, nil
	}
	e := newEnvCfg(t, script, sk, engine.Config{Kept: k})
	b := e.bot("ria", domain.BotPermissions{})
	r := domain.Routine{ID: domain.NewID(), CreatedBy: domain.CreatedByChief, RoutineInput: domain.RoutineInput{BotID: b.ID, Name: "New mail", Prompt: "Read it.",
		Notify: domain.NotifyNever, RoutineOptions: domain.RoutineOptions{Beside: true}}}
	if err := e.store.CreateRoutine(e.ctx, r); err != nil {
		t.Fatal(err)
	}
	if err := e.eng.EnqueueRoutine(e.ctx, r, domain.RoutineRun{ID: domain.NewID(), RoutineID: r.ID, ScheduledFor: domain.Now()}); err != nil {
		t.Fatal(err)
	}
	e.waitFor("run finished", func() bool { _, n := sk.last(); return n == 1 })
	rt := e.fake.Last()
	cfg := rt.Config()
	if !cfg.Lean || cfg.Bare || len(cfg.MCPServers) != 1 || !strings.Contains(cfg.SystemPrompt, "The work of a kept run.") || len(cfg.SystemPrompt) > 2000 {
		t.Fatalf("lean %v, %d servers, prompt:\n%s", cfg.Lean, len(cfg.MCPServers), cfg.SystemPrompt)
	}
	p := fakeruntime.PromptText(rt.Prompts()[0])
	if !strings.Contains(p, "What Acorn knows for New mail.") || !strings.Contains(p, "Read it.") || k.turn == "" {
		t.Fatalf("prompt %q, turn %q", p, k.turn)
	}
	if decision.OptionID != "n" {
		t.Errorf("a kept run got %+v", decision)
	}
	got, _ := e.store.Bot(e.ctx, b.ID)
	if got.UnreadCount != 0 || got.LastItemPreview != nil {
		t.Errorf("unread %d, preview %v", got.UnreadCount, got.LastItemPreview)
	}
	e.send(b, engine.MessageInput{Text: "hi"})
	e.waitFor("chat", func() bool { return e.idle(b) && e.fake.Last() != rt && len(e.fake.Last().Prompts()) == 1 })
	if p := fakeruntime.PromptText(e.fake.Last().Prompts()[0]); strings.Contains(p, "I have noted it") || !strings.Contains(p, "[News, fresh: true]") || e.fake.Last().Config().Lean {
		t.Errorf("the chat heard of the run: %q", p)
	}
	if len(k.reported) != 0 {
		t.Errorf("nobody got the answer of this run: %q", k.reported)
	}
	// The bot shows as idle a moment before this is told.
	e.waitFor("the answer in the chat", func() bool { k.mu.Lock(); defer k.mu.Unlock(); return len(k.answered) == 1 })
	r.ID, r.Name, r.Notify = domain.NewID(), "Morning brief", domain.NotifyAlways
	if err := e.store.CreateRoutine(e.ctx, r); err != nil {
		t.Fatal(err)
	}
	if err := e.eng.EnqueueRoutine(e.ctx, r, domain.RoutineRun{ID: domain.NewID(), RoutineID: r.ID, ScheduledFor: domain.Now()}); err != nil {
		t.Fatal(err)
	}
	e.waitFor("second run finished", func() bool { _, n := sk.last(); return n == 2 })
	if len(k.reported) != 1 || k.reported[0] != "I have noted it." {
		t.Errorf("reported %q", k.reported)
	}
	// What Acorn changed is in the message, and in what the push gets.
	if text, _ := sk.last(); text != "I have noted it. Is it over?" {
		t.Errorf("the push says %q", text)
	}
	items, _, _ := e.store.ListItems(e.ctx, b.ThreadID, 0, 0, 50)
	if !slices.ContainsFunc(items, func(it domain.Item) bool { return domain.Deref(it.Text) == "I have noted it. Is it over?" }) {
		t.Error("the message has the old text")
	}
}

// When Acorn cannot read whose routine it is, the run gets no session: one with
// all tools of the bot would read mail that nobody watches.
func TestKeptRunWithoutItsRoutineDoesNotOpen(t *testing.T) {
	t.Parallel()
	sk := &sink{}
	e := newEnvCfg(t, nil, sk, engine.Config{Kept: &kept{}})
	b := e.bot("ria", domain.BotPermissions{Shell: true})
	r := domain.Routine{ID: domain.NewID(), CreatedBy: domain.CreatedByChief, RoutineInput: domain.RoutineInput{BotID: b.ID, Name: "New mail", Prompt: "Read it.",
		Notify: domain.NotifyNever, RoutineOptions: domain.RoutineOptions{Beside: true}}}
	e.inStore("ALTER TABLE routines RENAME TO gone")
	if err := e.eng.EnqueueRoutine(e.ctx, r, domain.RoutineRun{ID: domain.NewID(), RoutineID: r.ID, ScheduledFor: domain.Now()}); err != nil {
		t.Fatal(err)
	}
	e.waitFor("run finished", func() bool { _, n := sk.last(); return n == 1 })
	if n := len(e.promptTexts()); n != 0 {
		t.Fatalf("it ran with %+v", e.fake.Last().Config())
	}
}

// A brief from half of what Acorn knows would say that nothing is due: the run
// fails instead, and the brain is not asked.
func TestAKeptRunFailsWithoutWhatItNeeds(t *testing.T) {
	t.Parallel()
	sk, k := &sink{}, &kept{lost: errors.New("the database is locked")}
	e := newEnvCfg(t, func(context.Context, *fakeruntime.Runtime, runtime.PromptRequest) (runtime.TurnResult, error) {
		t.Error("the brain got a prompt")
		return runtime.TurnResult{StopReason: runtime.StopEndTurn}, nil
	}, sk, engine.Config{Kept: k})
	b := e.bot("ria", domain.BotPermissions{})
	r := domain.Routine{ID: domain.NewID(), CreatedBy: domain.CreatedByChief, RoutineInput: domain.RoutineInput{BotID: b.ID, Name: "Morning brief", Prompt: "Write it.",
		Notify: domain.NotifyAlways, RoutineOptions: domain.RoutineOptions{Beside: true}}}
	if err := e.store.CreateRoutine(e.ctx, r); err != nil {
		t.Fatal(err)
	}
	if err := e.eng.EnqueueRoutine(e.ctx, r, domain.RoutineRun{ID: domain.NewID(), RoutineID: r.ID, ScheduledFor: domain.Now()}); err != nil {
		t.Fatal(err)
	}
	e.waitFor("the end of the run", func() bool { _, n := sk.last(); return n == 1 })
	if sk.mu.Lock(); sk.oks[0] {
		t.Error("the run counts as good")
	}
	sk.mu.Unlock()
	if !slices.ContainsFunc(e.items(b), func(it domain.Item) bool { return strings.Contains(domain.Deref(it.Text), "the database is locked") }) {
		t.Error("the user does not see why")
	}
}
