package engine_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/engine/fakeruntime"
	"acorn/internal/runtime"
)

type kept struct {
	turn     string
	reported []string
	answered []string
}

func (*kept) ChatNews(_ context.Context, _ string, fresh bool) (string, []string) {
	return "[News, fresh: " + fmt.Sprint(fresh) + "]\n\n", nil
}

func (*kept) SessionPrompt(context.Context, string) string { return "The work of a kept run." }
func (k *kept) Reported(_ context.Context, _ string, _ domain.Routine, text string) string {
	k.reported = append(k.reported, text)
	return text + " Is it over?"
}
func (k *kept) Answered(_ context.Context, _, text string) { k.answered = append(k.answered, text) }

func (k *kept) RunContext(_ context.Context, _ domain.Bot, r domain.Routine, turnID string) string {
	k.turn = turnID
	return "What Acorn knows for " + r.Name + ".\n\n"
}

// A routine that Acorn keeps runs with a short prompt and without the
// agent's own tools; its words are for nobody, and it asks nobody.
func TestKeptRun(t *testing.T) {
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
	e := newEnvWith(t, script, sk, func(_ string, d *engine.Deps) {})
	e.eng.SetKept(k)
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
	if len(k.answered) != 1 {
		t.Errorf("answers in the chat: %q", k.answered)
	}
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
