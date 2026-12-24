package engine_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/engine/fakeruntime"
	"acorn/internal/runtime"
	"acorn/internal/tools"
)

// besideScript holds routine turns of beside sessions until release is
// closed; the chat answers at once.
func besideScript(release chan struct{}) fakeruntime.Script {
	return func(ctx context.Context, r *fakeruntime.Runtime, req runtime.PromptRequest) (runtime.TurnResult, error) {
		if r.Config().Env["ACORN_ROUTINE_ID"] != "" {
			select {
			case <-release:
			case <-r.CancelCh():
				return runtime.TurnResult{StopReason: runtime.StopCancelled}, nil
			case <-ctx.Done():
				return runtime.TurnResult{}, ctx.Err()
			}
			r.Host().Emit(runtime.TextDelta{Channel: "message", Text: "The disk is full."})
		} else {
			r.Host().Emit(runtime.TextDelta{Channel: "message", Text: "Hello from the chat."})
		}
		return runtime.TurnResult{StopReason: runtime.StopEndTurn}, nil
	}
}

func (e *env) start(b domain.Bot, o domain.RoutineOptions) (domain.Routine, domain.RoutineRun) {
	e.t.Helper()
	r := domain.Routine{ID: domain.NewID(), RoutineInput: domain.RoutineInput{BotID: b.ID, Name: "Disk check", Prompt: "Check the disk.",
		Notify: domain.NotifyOnFindings, RoutineOptions: o}}
	if err := e.store.CreateRoutine(e.ctx, r); err != nil {
		e.t.Fatal(err)
	}
	run := domain.RoutineRun{ID: domain.NewID(), RoutineID: r.ID, ScheduledFor: domain.Now()}
	if err := e.eng.EnqueueRoutine(e.ctx, r, run); err != nil {
		e.t.Fatal(err)
	}
	return r, run
}

func (e *env) status(b domain.Bot) domain.BotStatus {
	cur, err := e.store.Bot(e.ctx, b.ID)
	if err != nil {
		e.t.Fatal(err)
	}
	return e.eng.StatusOf(cur)
}

// chatPrompts are the prompts the chat's own sessions got.
func (e *env) chatPrompts() []string {
	var out []string
	for _, r := range e.fake.Runtimes() {
		if r.Config().Env["ACORN_ROUTINE_ID"] == "" {
			for _, p := range r.Prompts() {
				out = append(out, fakeruntime.PromptText(p))
			}
		}
	}
	return out
}

func TestBesideRunLeavesTheChatFree(t *testing.T) {
	release := make(chan struct{})
	sk := &sink{}
	e := newEnvWith(t, besideScript(release), sk)
	b := e.bot("ria", domain.BotPermissions{})
	e.send(b, engine.MessageInput{Text: "hi"})
	e.waitFor("first answer", func() bool { return e.lastAssistant(b) == "Hello from the chat." && e.idle(b) })

	r, run := e.start(b, domain.RoutineOptions{Beside: true})
	e.waitFor("run beside the chat", func() bool { return len(e.status(b).Beside) == 1 })
	st := e.status(b)
	if st.State != domain.StateIdle || st.CurrentTurnID != nil || st.QueueLength != 0 {
		t.Fatalf("the chat is busy: %+v", st)
	}
	if x := st.Beside[0]; x.RoutineID != r.ID || x.RunID != run.ID || x.RoutineName != "Disk check" || x.TurnID == "" {
		t.Fatalf("beside %+v", x)
	}
	// Tool calls of the run's session belong to its turn, not to the chat.
	ctx := tools.WithRoutine(e.ctx, r.ID)
	key := engine.CallerKey(ctx, b.ID, "", "")
	if e.eng.CurrentTurn(key) != st.Beside[0].TurnID || e.eng.CurrentTrigger(key) != "routine" || e.eng.CurrentTrigger(b.ID) != "" {
		t.Fatal("the session of the call is not found")
	}
	// The status shows the run before its session has started.
	e.waitFor("session of the run", func() bool {
		return len(e.fake.Last().Config().MCPServers) > 0 && e.fake.Last().Config().Env["ACORN_ROUTINE_ID"] != ""
	})
	cfg := e.fake.Last().Config()
	if cfg.ResumeID != "" || cfg.MCPServers[0].Headers[tools.RoutineHeader] != r.ID || !strings.Contains(cfg.SystemPrompt, "beside your chat") {
		t.Fatalf("session config: resume %q headers %v", cfg.ResumeID, cfg.MCPServers[0].Headers)
	}

	// The user can talk meanwhile, and stopping the chat leaves the run alone.
	e.send(b, engine.MessageInput{Text: "are you there?"})
	e.waitFor("answer while the run works", func() bool { return len(e.chatPrompts()) == 2 && e.idle(b) })
	e.eng.Cancel(e.ctx, b.ID)
	if len(e.status(b).Beside) != 1 {
		t.Fatal("the run ended")
	}

	close(release)
	e.waitFor("run finished", func() bool { _, n := sk.last(); return n == 1 })
	if got := e.lastAssistant(b); got != "The disk is full." {
		t.Fatalf("answer %q", got)
	}
	items := e.items(b)
	var answer domain.Item
	for _, it := range items {
		if domain.Deref(it.Text) == "The disk is full." {
			answer = it
		}
	}
	if data := string(answer.Data); !strings.Contains(data, `"name":"Disk check"`) || strings.Contains(data, "quiet") {
		t.Fatalf("answer data %s", data)
	}
	e.waitFor("list empty", func() bool { return len(e.status(b).Beside) == 0 })
	if !e.fake.Last().Closed() {
		t.Error("the run's session is still open")
	}

	// The chat's session learns of the result, once.
	e.send(b, engine.MessageInput{Text: "what about the disk?"})
	e.waitFor("third turn", func() bool { return len(e.chatPrompts()) == 3 && e.idle(b) })
	e.send(b, engine.MessageInput{Text: "thanks"})
	e.waitFor("fourth turn", func() bool { return len(e.chatPrompts()) == 4 && e.idle(b) })
	ps := e.chatPrompts()
	if !strings.Contains(ps[2], `"Disk check" ran beside this chat and told the user: The disk is full.`) || strings.Contains(ps[3], "Disk check") {
		t.Fatalf("prompts\n%s\n---\n%s", ps[2], ps[3])
	}
}

func TestBesideRunsAreStoppedAndLimited(t *testing.T) {
	release := make(chan struct{})
	sk := &sink{}
	e := newEnvWith(t, besideScript(release), sk)
	b := e.bot("ria", domain.BotPermissions{})
	var runs []domain.RoutineRun
	for range 5 {
		_, run := e.start(b, domain.RoutineOptions{Beside: true})
		runs = append(runs, run)
	}
	e.waitFor("four at work", func() bool { return len(e.status(b).Beside) == 4 })
	working := map[string]bool{}
	for _, x := range e.status(b).Beside {
		working[x.RunID] = true
	}
	var waiting, busy string
	for _, r := range runs {
		if working[r.ID] {
			busy = r.ID
		} else {
			waiting = r.ID
		}
	}
	if e.eng.StopRoutineRun(e.ctx, b.ID, "nope") {
		t.Fatal("stopped an unknown run")
	}
	// Stopping one lets the fifth start.
	if !e.eng.StopRoutineRun(e.ctx, b.ID, busy) {
		t.Fatal("not stopped")
	}
	e.waitFor("the fifth starts", func() bool {
		for _, x := range e.status(b).Beside {
			if x.RunID == waiting {
				return true
			}
		}
		return false
	})
	close(release)
	e.waitFor("all finished", func() bool { _, n := sk.last(); return n == 5 })
}

// An approval that a run beside the chat asks for shows on that run and
// does not make the chat wait.
func TestBesideApproval(t *testing.T) {
	e := newEnvWith(t, func(ctx context.Context, r *fakeruntime.Runtime, req runtime.PromptRequest) (runtime.TurnResult, error) {
		r.Host().RequestPermission(ctx, runtime.PermissionRequest{ToolCall: runtime.ToolCall{ID: "t1", Title: "Delete all", Kind: "delete"},
			Options: []runtime.PermissionOption{{ID: "y", Kind: "allow_once"}, {ID: "n", Kind: "reject_once"}}})
		return runtime.TurnResult{StopReason: runtime.StopEndTurn, FinalText: "done"}, nil
	}, &sink{})
	b := e.bot("ria", domain.BotPermissions{})
	e.start(b, domain.RoutineOptions{Beside: true})
	e.waitFor("waiting run", func() bool { s := e.status(b); return len(s.Beside) == 1 && s.Beside[0].Waiting })
	if s := e.status(b); s.State != domain.StateIdle {
		t.Fatalf("chat state %s", s.State)
	}
	pending, _ := e.store.ApprovalRequests(e.ctx, domain.ApprovalPending, 10)
	if len(pending) != 1 {
		t.Fatalf("%d approvals", len(pending))
	}
	e.eng.BotRemoved(e.ctx, b.ID) // stops the run too
	e.waitFor("gone", func() bool { return len(e.status(b).Beside) == 0 })
}

// A model of the same agent runs in the chat's session, which goes back to
// the bot's own model after; a model of another agent runs beside it.
func TestRoutineModel(t *testing.T) {
	sk := &sink{}
	e := newEnvWith(t, say("ok"), sk)
	e.fake.SetModelOK, e.fake.Resume = true, true
	b := e.bot("ria", domain.BotPermissions{})
	e.send(b, engine.MessageInput{Text: "hi"})
	e.waitFor("chat", func() bool { return len(e.chatPrompts()) == 1 && e.idle(b) })
	small := domain.Brain{Kind: "acp", AgentID: "fake", Model: "small", Options: map[string]string{"effort": "low"}}
	e.start(b, domain.RoutineOptions{Brain: &small})
	e.waitFor("run", func() bool { _, n := sk.last(); return n == 1 && e.idle(b) })
	if n := len(e.fake.Runtimes()); n != 1 {
		t.Fatalf("%d sessions", n)
	}
	if br := e.fake.Last().Brain; br.Model != "small" || br.Options["effort"] != "low" {
		t.Fatalf("run used %+v", br)
	}
	for _, it := range e.items(b) {
		if it.Kind == domain.KindTurnSummary && strings.Contains(string(it.Data), "small") {
			goto told
		}
	}
	t.Fatal("the summary does not name the model of the run")
told:
	e.send(b, engine.MessageInput{Text: "again"})
	e.waitFor("chat again", func() bool { return len(e.chatPrompts()) == 3 && e.idle(b) })
	// The effort of the run cannot be taken back in a live session, so the
	// chat's session was opened again with the bot's own settings.
	if br := e.fake.Last().Brain; br.Model != "m1" || br.Options["effort"] != "" || e.fake.Last().Config().ResumeID == "" {
		t.Fatalf("chat uses %+v", br)
	}
	if n := count(e.items(b), domain.KindHandoff); n != 0 {
		t.Fatalf("%d handoffs", n)
	}

	foreign := domain.Brain{Kind: "api", AgentID: "other", Model: "x"}
	e.start(b, domain.RoutineOptions{Brain: &foreign})
	e.waitFor("run of the other agent", func() bool { _, n := sk.last(); return n == 2 })
	if cfg := e.other.Last().Config(); cfg.Env["ACORN_ROUTINE_ID"] == "" {
		t.Fatal("a model of another agent did not run beside the chat")
	}
}

// Runs are told what was reported before and which runs they stand for.
func TestRoutineMemoryInPrompt(t *testing.T) {
	sk := &sink{}
	e := newEnvWith(t, say("ok"), sk)
	b := e.bot("ria", domain.BotPermissions{})
	r := domain.Routine{ID: domain.NewID(), RoutineInput: domain.RoutineInput{BotID: b.ID, Name: "Bills", Prompt: "Find bills.", Notify: domain.NotifyOnFindings}}
	_ = e.store.AddRoutineReport(e.ctx, domain.RoutineReport{ID: domain.NewID(), RoutineID: r.ID, Text: "Bill 12 is due.", CreatedAt: domain.Now()})
	r.MissedRuns = &domain.MissedRuns{Count: 2, First: domain.Now(), Last: domain.Now()}
	run := func() string {
		_, before := sk.last()
		if err := e.eng.EnqueueRoutine(e.ctx, r, domain.RoutineRun{ID: domain.NewID(), ScheduledFor: domain.Now()}); err != nil {
			t.Fatal(err)
		}
		e.waitFor("run", func() bool { _, n := sk.last(); return n == before+1 })
		ps := e.chatPrompts()
		return ps[len(ps)-1]
	}
	p := run()
	for _, want := range []string{"Bill 12 is due.", "Do not report the same things again", "stands for 2 earlier runs", "Find bills."} {
		if !strings.Contains(p, want) {
			t.Errorf("prompt lacks %q:\n%s", want, p)
		}
	}
	r.Remember, r.MissedRuns = domain.Ptr(false), nil
	if p := run(); strings.Contains(p, "Bill 12") || strings.Contains(p, "earlier runs") {
		t.Errorf("prompt:\n%s", p)
	}
}

// A run beside the chat that starts background tasks reads their results in
// a session of its own too: the chat never waits for it, and the run ends
// once, with the answer of that turn.
func TestBesideRunWithTasks(t *testing.T) {
	gate := make(chan struct{})
	var eng *engine.Engine
	var results string
	sk := &sink{}
	e := newEnvWith(t, func(ctx context.Context, r *fakeruntime.Runtime, req runtime.PromptRequest) (runtime.TurnResult, error) {
		text, cfg := fakeruntime.PromptText(req), r.Config()
		say := func(s string) (runtime.TurnResult, error) {
			r.Say(s)
			return runtime.TurnResult{StopReason: runtime.StopEndTurn, FinalText: s}, nil
		}
		switch {
		case cfg.Env["ACORN_TASK_ID"] != "":
			select {
			case <-gate:
			case <-ctx.Done():
				return runtime.TurnResult{}, ctx.Err()
			}
			return say("disk 93%")
		case cfg.Env["ACORN_ROUTINE_ID"] == "":
			return say("Hello from the chat.")
		case strings.Contains(text, "tasks have ended"):
			results = text
			return say("The disk is nearly full.")
		}
		_, err := eng.StartTasks(tools.WithRoutine(ctx, cfg.Env["ACORN_ROUTINE_ID"]),
			engine.TaskStart{OwnerID: cfg.BotID, Specs: []domain.TaskSpec{{Title: "Measure", Prompt: "measure the disk"}}})
		if err != nil {
			return say("failed: " + err.Error())
		}
		return say("I started a check.")
	}, sk)
	eng = e.eng
	b := e.bot("ria", domain.BotPermissions{})
	r, run := e.start(b, domain.RoutineOptions{Beside: true})
	e.waitFor("the run waits for its task", func() bool {
		return e.lastAssistant(b) == "I started a check." && len(e.status(b).Beside) == 0
	})
	if _, n := sk.last(); n != 0 {
		t.Fatal("the run ended before its task")
	}
	close(gate)
	e.waitFor("run finished", func() bool { _, n := sk.last(); return n == 1 })
	if res, _ := sk.last(); res != "The disk is nearly full." {
		t.Fatalf("result %+v", res)
	}
	for _, want := range []string{r.Prompt, "I started a check.", "disk 93%"} {
		if !strings.Contains(results, want) {
			t.Errorf("%q is missing in\n%s", want, results)
		}
	}
	var d domain.TaskResultsData
	for _, it := range e.items(b) {
		if it.Kind == domain.KindTaskResults {
			_ = json.Unmarshal(it.Data, &d)
		}
	}
	if d.Routine == nil || !d.Routine.Beside || d.Routine.RunID != run.ID || d.Done != 1 {
		t.Fatalf("results item %+v", d)
	}
	// The chat hears the outcome, not the remark in between.
	e.send(b, engine.MessageInput{Text: "hi"})
	e.waitFor("chat", func() bool { return e.lastAssistant(b) == "Hello from the chat." && e.idle(b) })
}
