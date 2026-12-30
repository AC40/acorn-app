package engine_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/engine/fakeruntime"
	"acorn/internal/events"
	"acorn/internal/files"
	"acorn/internal/groups"
	"acorn/internal/runtime"
	"acorn/internal/store"
	"acorn/internal/store/storetest"
)

type crew struct {
	eng   *engine.Engine
	specs map[string]engine.TaskStart

	mu      sync.Mutex
	gate    chan struct{}
	running int
	peak    int
	main    []string
	tasks   []string
}

func (c *crew) script(ctx context.Context, r *fakeruntime.Runtime, req runtime.PromptRequest) (runtime.TurnResult, error) {
	text := fakeruntime.PromptText(req)
	cfg := r.Config()
	say := func(s string) (runtime.TurnResult, error) {
		r.Say(s)
		return runtime.TurnResult{StopReason: runtime.StopEndTurn, FinalText: s}, nil
	}
	if fakeruntime.SessionOf(cfg).TaskID() == "" {
		c.mu.Lock()
		c.main = append(c.main, text)
		c.mu.Unlock()
		for word, st := range c.specs {
			if strings.Contains(text, word) && !strings.Contains(text, "tasks have ended") {
				st.OwnerID, st.GroupID = cfg.BotID, fakeruntime.SessionOf(cfg).GroupID()
				if _, err := c.eng.StartTasks(ctx, st); err != nil {
					return say("start failed: " + err.Error())
				}
				return say("started")
			}
		}
		if strings.Contains(text, "BREAK") {
			return runtime.TurnResult{}, errors.New("the model broke")
		}
		if strings.Contains(text, "HANG") {
			<-ctx.Done()
			return runtime.TurnResult{}, ctx.Err()
		}
		if strings.Contains(text, "LISTEN") {
			c.mu.Lock()
			gate := c.gate
			c.mu.Unlock()
			select {
			case <-gate:
			case <-ctx.Done():
			}
		}
		if strings.Contains(text, "tasks have ended") {
			if strings.Contains(text, "SLOWREAD") {
				<-ctx.Done()
			}
			return say("collected")
		}
		return say("main: ok")
	}
	c.mu.Lock()
	c.tasks = append(c.tasks, text)
	c.running++
	c.peak = max(c.peak, c.running)
	gate := c.gate
	c.mu.Unlock()
	defer func() { c.mu.Lock(); c.running--; c.mu.Unlock() }()
	r.Host().Emit(runtime.ToolCall{ID: domain.NewID(), Title: "Look around", Kind: "read", Status: "completed"})
	switch {
	case strings.Contains(text, "FAIL"):
		return runtime.TurnResult{}, errors.New("the model broke")
	case strings.Contains(text, "TWOSTEP"):
		r.Say("I look first.")
		r.Host().Emit(runtime.ToolCall{ID: domain.NewID(), Title: "Look again", Kind: "read", Status: "completed"})
		r.Say("The answer is 7.")
		return runtime.TurnResult{StopReason: runtime.StopEndTurn, FinalText: "I look first.The answer is 7."}, nil
	case strings.Contains(text, "LASTMOMENT"):
		<-ctx.Done()
		return say("done just in time")
	case strings.Contains(text, "has now allowed it"):
		return say("did it after the late yes")
	case strings.Contains(text, "expired before I could answer"):
		return say("asked once more")
	case strings.Contains(text, "GIVEUP"):
		askAndGiveUp(ctx, c.eng.Store, r)
		return say("gave up")
	case strings.Contains(text, "ASK"):
		d := r.Host().RequestPermission(ctx, runtime.PermissionRequest{ToolCall: runtime.ToolCall{ID: "x", Title: "Delete it", Kind: "delete"},
			Options: []runtime.PermissionOption{{ID: "y", Kind: "allow_once"}, {ID: "n", Kind: "reject_once"}}})
		if d.Cancelled {
			return runtime.TurnResult{StopReason: runtime.StopCancelled}, nil
		}
		return say("permission " + d.OptionID)
	case (strings.Contains(text, "WAIT") || strings.Contains(text, "server restarted while you worked")) && !strings.Contains(text, "HURRY"):
		select {
		case <-gate:
		case <-r.CancelCh():
			return runtime.TurnResult{StopReason: runtime.StopCancelled}, nil
		case s := <-r.SteerCh():
			return say("steered: " + fakeruntime.PromptText(runtime.PromptRequest{Content: s}))
		case <-ctx.Done():
			return runtime.TurnResult{}, ctx.Err()
		}
	}
	i := strings.LastIndex(text, "]\n\n")
	return say("result of " + strings.TrimSpace(text[i+3:]))
}

func (c *crew) busy() int { c.mu.Lock(); defer c.mu.Unlock(); return c.running }
func (c *crew) most() int { c.mu.Lock(); defer c.mu.Unlock(); return c.peak }
func (c *crew) jobs() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.tasks...)
}
func (c *crew) open() { c.mu.Lock(); defer c.mu.Unlock(); close(c.gate) }
func (c *crew) mains() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.main...)
}

type taskEnv struct {
	*env
	crew  *crew
	dir   string
	bus   *events.Bus
	heard atomic.Pointer[func(msg string)]
}

type heardLog struct {
	slog.Handler
	te *taskEnv
}

func (h heardLog) Handle(ctx context.Context, r slog.Record) error {
	if f := h.te.heard.Load(); f != nil {
		(*f)(r.Message)
	}
	return h.Handler.Handle(ctx, r)
}

var taskPerms = domain.BotPermissions{MessageBots: true, Shell: true, Network: true}

func newTaskEnv(t *testing.T, specs map[string]engine.TaskStart, sink engine.RoutineSink) *taskEnv {
	t.Helper()
	te := &taskEnv{crew: &crew{specs: specs, gate: make(chan struct{})}, dir: t.TempDir()}
	te.start(t, sink)
	t.Cleanup(func() { te.eng.Stop(); te.store.Close() })
	return te
}

func (te *taskEnv) start(t *testing.T, sink engine.RoutineSink) {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(ctx, storetest.File(t, filepath.Join(te.dir, "a.db")), store.NewDevSealer())
	if err != nil {
		t.Fatal(err)
	}
	bus := events.NewBus(8192)
	ref := new(engine.Ref)
	deps := testDeps(st, bus, ref, te.dir)
	deps.Log = slog.New(heardLog{Handler: slog.Default().Handler(), te: te})
	fake := &fakeruntime.Factory{Kind: "acp", AgentID: "fake", Script: te.crew.script, Resume: true}
	if sink != nil {
		deps.Routines = sink
	}
	eng := engine.New(ref, deps, engine.Config{Factories: []runtime.Factory{fake}, BaseURL: "http://127.0.0.1:1", CancelGrace: 200 * time.Millisecond})
	te.env = &env{t: t, ctx: ctx, dir: te.dir, store: st, bus: bus, appr: deps.Approvals, eng: eng, groups: groups.New(st, bus, deps.Approvals, eng), fake: fake}
	te.crew.eng = eng
	te.bus = bus
	if err := eng.Start(ctx); err != nil {
		t.Fatal(err)
	}
}

func (te *taskEnv) restart(sink engine.RoutineSink) {
	te.eng.Stop()
	te.store.Close()
	te.start(te.t, sink)
}

func (te *taskEnv) all(b domain.Bot) []domain.Task {
	te.t.Helper()
	ts, err := te.eng.Tasks(te.ctx, store.TaskFilter{OwnerID: b.ID, OldestFirst: true})
	if err != nil {
		te.t.Fatal(err)
	}
	return ts
}

func (te *taskEnv) states(b domain.Bot) string {
	var s []string
	for _, t := range te.all(b) {
		s = append(s, string(t.State))
	}
	return strings.Join(s, ",")
}

func (te *taskEnv) woken() []string {
	var out []string
	for _, p := range te.crew.mains() {
		if strings.Contains(p, "tasks have ended") {
			out = append(out, p)
		}
	}
	return out
}

func (te *taskEnv) settle() {
	te.t.Helper()
	ctx, cancel := context.WithTimeout(te.ctx, 30*time.Second)
	defer cancel()
	if !te.eng.Quiet(ctx) {
		te.t.Fatal("the bots do not come to rest")
	}
}

func prompts(ps ...string) []domain.TaskSpec {
	var out []domain.TaskSpec
	for i, p := range ps {
		out = append(out, domain.TaskSpec{Title: fmt.Sprintf("Job %d", i+1), Prompt: p})
	}
	return out
}

func TestTasksRunBesideTheChatAndWakeOnce(t *testing.T) {
	t.Parallel()
	te := newTaskEnv(t, map[string]engine.TaskStart{"split": {Specs: prompts("alpha WAIT", "beta WAIT", "gamma FAIL")}}, nil)
	b := te.bot("ada", taskPerms)
	te.say(b, "please split")
	te.waitFor("two running, one failed", func() bool { return te.states(b) == "running,running,failed" })
	te.say(b, "how are you?")
	te.waitFor("answer", func() bool { return len(te.crew.mains()) == 2 })
	if p := te.crew.mains()[1]; !strings.Contains(p, "Your background tasks that run now") || !strings.Contains(p, "Job 1") {
		t.Fatalf("chat prompt %q", p)
	}
	if len(te.woken()) != 0 {
		t.Fatal("woken before the batch ended")
	}
	te.crew.open()
	te.waitFor("wake", func() bool { return len(te.woken()) == 1 && te.idle(b) })
	te.settle()
	w := te.woken()
	if len(w) != 1 {
		t.Fatalf("woken %d times", len(w))
	}
	for _, want := range []string{"result of alpha", "result of beta", "the model broke", `state="failed"`} {
		if !strings.Contains(w[0], want) {
			t.Errorf("results miss %q:\n%s", want, w[0])
		}
	}
	items := te.items(b)
	if count(items, domain.KindTasks) != 1 || count(items, domain.KindTaskResults) != 1 || count(items, domain.KindToolCall) != 0 {
		t.Fatalf("chat %v", kinds(items))
	}
	ts := te.all(b)
	if ts[0].Steps == 0 || ts[0].Activity != "Look around" || domain.Deref(ts[0].Result) != "result of alpha WAIT" || ts[0].DeliveredAt == nil {
		t.Fatalf("task %+v", ts[0])
	}
	te.waitFor("closed", func() bool {
		for _, r := range te.fake.Runtimes() {
			if fakeruntime.SessionOf(r.Config()).TaskID() != "" && !r.Closed() {
				return false
			}
		}
		return true
	})
}

func TestResultsMarkerStandsWhereTheyAreRead(t *testing.T) {
	t.Parallel()
	te := newTaskEnv(t, map[string]engine.TaskStart{"split": {Specs: prompts("alpha", "beta")}}, nil)
	b := te.bot("ada", taskPerms)
	te.say(b, "please split")
	te.waitFor("wake", func() bool { return len(te.woken()) == 1 && te.idle(b) })
	te.settle()
	var order []domain.ItemKind
	for _, it := range te.items(b) {
		switch it.Kind {
		case domain.KindTaskResults, domain.KindAssistantMessage, domain.KindTurnSummary:
			order = append(order, it.Kind)
		}
	}
	want := []domain.ItemKind{domain.KindAssistantMessage, domain.KindTurnSummary, domain.KindTaskResults, domain.KindAssistantMessage, domain.KindTurnSummary}
	if !slices.Equal(order, want) {
		t.Fatalf("order %v", order)
	}
}

func TestTaskSessionIsMarkedAndSeparate(t *testing.T) {
	t.Parallel()
	te := newTaskEnv(t, map[string]engine.TaskStart{"split": {Specs: []domain.TaskSpec{{Title: "With chat", Prompt: "alpha", Context: "chat"}}}}, nil)
	b := te.bot("ada", taskPerms)
	te.say(b, "the door is blue; split")
	te.waitFor("wake", func() bool { return len(te.woken()) == 1 })
	task := te.all(b)[0]
	var cfg runtime.SessionConfig
	for _, r := range te.fake.Runtimes() {
		if fakeruntime.SessionOf(r.Config()).TaskID() == task.ID {
			cfg = r.Config()
		}
	}
	if !strings.Contains(cfg.SystemPrompt, "This session is a background task") {
		t.Fatalf("config %+v", cfg)
	}
	if p := te.crew.jobs()[0]; !strings.Contains(p, "the door is blue") || !strings.HasSuffix(p, "alpha") {
		t.Fatalf("prompt %q", p)
	}
	main, err := te.store.RuntimeSession(te.ctx, b.ID, "acp:fake:")
	if err != nil {
		t.Fatal(err)
	}
	own, err := te.store.RuntimeSession(te.ctx, b.ID, "acp:fake:#"+task.ID)
	if err != nil || own.SessionID == main.SessionID {
		t.Fatalf("sessions %v %v %v", main.SessionID, own.SessionID, err)
	}
}

func TestTaskResultIsTheLastMessageAndTitleIsShort(t *testing.T) {
	t.Parallel()
	te := newTaskEnv(t, map[string]engine.TaskStart{"split": {Specs: []domain.TaskSpec{{Prompt: "TWOSTEP please find out how many lamps there are, in the house"}}}}, nil)
	b := te.bot("ada", taskPerms)
	te.say(b, "split")
	te.waitFor("wake", func() bool { return len(te.woken()) == 1 })
	task := te.all(b)[0]
	if r := domain.Deref(task.Result); r != "The answer is 7." {
		t.Errorf("result %q", r)
	}
	if task.Title != "TWOSTEP please find out how many lamps there…" {
		t.Errorf("title %q", task.Title)
	}
}

func TestTaskReportEach(t *testing.T) {
	t.Parallel()
	te := newTaskEnv(t, map[string]engine.TaskStart{"split": {Specs: prompts("alpha", "beta WAIT"), Report: domain.ReportEach}}, nil)
	b := te.bot("ada", taskPerms)
	te.say(b, "split")
	te.waitFor("first wake", func() bool { return len(te.woken()) == 1 })
	te.crew.open()
	te.waitFor("second wake", func() bool { return len(te.woken()) == 2 })
	if w := te.woken()[1]; strings.Contains(w, "alpha") || !strings.Contains(w, "beta") {
		t.Fatalf("second %q", w)
	}
}

func TestTaskLimitsQueueTheRest(t *testing.T) {
	t.Parallel()
	te := newTaskEnv(t, map[string]engine.TaskStart{"split": {Specs: prompts("a WAIT", "b WAIT", "c WAIT", "d WAIT", "e WAIT", "f WAIT")}}, nil)
	b := te.bot("ada", taskPerms)
	te.say(b, "split")
	te.waitFor("four running", func() bool { return te.states(b) == "running,running,running,running,queued,queued" })
	te.crew.open()
	te.waitFor("wake", func() bool { return len(te.woken()) == 1 })
	if te.crew.most() > 4 {
		t.Fatalf("peak %d", te.crew.most())
	}
}

func TestStopTasks(t *testing.T) {
	t.Parallel()
	te := newTaskEnv(t, map[string]engine.TaskStart{"split": {Specs: prompts("a WAIT", "b WAIT", "c WAIT", "d WAIT", "e WAIT")}}, nil)
	b := te.bot("ada", taskPerms)
	te.say(b, "split")
	te.waitFor("running", func() bool { return te.states(b) == "running,running,running,running,queued" && te.crew.busy() == 4 })
	if n, err := te.eng.StopTasks(te.ctx, store.TaskFilter{OwnerID: b.ID}, "user"); n != 5 || err != nil {
		t.Fatal(n, err)
	}
	te.waitFor("stopped", func() bool { return te.states(b) == "stopped,stopped,stopped,stopped,stopped" })
	te.settle()
	if len(te.woken()) != 0 {
		t.Fatal("the user stopped all of it: nothing should wake the bot")
	}
	if len(te.crew.jobs()) != 4 {
		t.Fatalf("a queued task ran: %d", len(te.crew.jobs()))
	}
	te.say(b, "hello")
	te.waitFor("told", func() bool { m := te.crew.mains(); return strings.Contains(m[len(m)-1], `stoppedBy="user"`) })
	te.say(b, "hello again")
	te.waitFor("not told twice", func() bool { m := te.crew.mains(); return strings.HasSuffix(m[len(m)-1], "hello again") })
	if m := te.crew.mains(); strings.Contains(m[len(m)-1], "stoppedBy") {
		t.Fatal("told twice")
	}
}

func TestStopOneTaskStillWakesForTheOthers(t *testing.T) {
	t.Parallel()
	te := newTaskEnv(t, map[string]engine.TaskStart{"split": {Specs: prompts("a WAIT", "b")}}, nil)
	b := te.bot("ada", taskPerms)
	te.say(b, "split")
	te.waitFor("b done", func() bool { return te.states(b) == "running,done" })
	if _, err := te.eng.StopTask(te.ctx, te.all(b)[0].ID, "user"); err != nil {
		t.Fatal(err)
	}
	te.waitFor("wake", func() bool { return len(te.woken()) == 1 })
	if w := te.woken()[0]; !strings.Contains(w, "result of b") || !strings.Contains(w, `state="stopped"`) {
		t.Fatalf("wake %q", w)
	}
}

func TestRedirectRunningTask(t *testing.T) {
	t.Parallel()
	for _, steer := range []bool{true, false} {
		t.Run(fmt.Sprintf("steer=%v", steer), func(t *testing.T) {
			te := newTaskEnv(t, map[string]engine.TaskStart{"split": {Specs: prompts("a WAIT")}}, nil)
			te.fake.Steerable = steer
			b := te.bot("ada", taskPerms)
			te.say(b, "split")
			te.waitFor("running", func() bool { return te.states(b) == "running" && te.crew.busy() == 1 })
			id := te.all(b)[0].ID
			if _, err := te.eng.MessageTask(te.ctx, "", id, engine.MessageInput{Text: "HURRY, only the first part"}); err != nil {
				t.Fatal(err)
			}
			te.waitFor("done", func() bool { return te.states(b) == "done" })
			res := domain.Deref(te.all(b)[0].Result)
			if !strings.Contains(res, "HURRY, only the first part") {
				t.Fatalf("result %q", res)
			}
			if n := len(te.crew.jobs()); n != map[bool]int{true: 1, false: 2}[steer] {
				t.Fatalf("%d turns", n)
			}
			te.waitFor("wake", func() bool { return len(te.woken()) == 1 })
			if w := te.woken()[0]; !strings.Contains(w, "wrote to it themselves") || strings.Index(w, "> HURRY, only the first part") > strings.Index(w, "<task ") {
				t.Fatalf("wake %q", w)
			}
		})
	}
}

func TestRedirectAnsweredAfterTheTurn(t *testing.T) {
	t.Parallel()
	te := newTaskEnv(t, map[string]engine.TaskStart{"split": {Specs: prompts("a WAIT")}}, nil)
	te.fake.Steerable, te.fake.SteerAnswer = true, 300*time.Millisecond
	b := te.bot("ada", taskPerms)
	te.say(b, "split")
	te.waitFor("running", func() bool { return te.states(b) == "running" && te.crew.busy() == 1 })
	if _, err := te.eng.MessageTask(te.ctx, "", te.all(b)[0].ID, engine.MessageInput{Text: "HURRY, only the first part"}); err != nil {
		t.Fatal(err)
	}
	te.waitFor("wake", func() bool { return te.states(b) == "done" && len(te.woken()) == 1 })
	if w := te.woken()[0]; !strings.Contains(w, "> HURRY, only the first part") || !strings.Contains(w, "steered:") {
		t.Fatalf("wake %q", w)
	}
	if n := len(te.crew.jobs()); n != 1 {
		t.Fatalf("%d turns", n)
	}
}

func TestMoreWorkForAnEndedTask(t *testing.T) {
	t.Parallel()
	te := newTaskEnv(t, map[string]engine.TaskStart{"split": {Specs: prompts("a")}}, nil)
	b := te.bot("ada", taskPerms)
	te.say(b, "split")
	te.waitFor("wake", func() bool { return len(te.woken()) == 1 && te.idle(b) })
	id := te.all(b)[0].ID
	if _, err := te.eng.MessageTask(te.ctx, b.ID, id, engine.MessageInput{Text: "and the second half"}); err != nil {
		t.Fatal(err)
	}
	te.waitFor("second wake", func() bool { return len(te.woken()) == 2 })
	if w := te.woken()[1]; !strings.Contains(w, "result of and the second half") {
		t.Fatalf("wake %q", w)
	}
	te.waitFor("idle", func() bool { return te.idle(b) })
	if _, err := te.eng.MessageTask(te.ctx, "", id, engine.MessageInput{Text: "user asks"}); err != nil {
		t.Fatal(err)
	}
	te.waitFor("done", func() bool { return strings.Contains(domain.Deref(te.all(b)[0].Result), "user asks") })
	te.settle()
	if len(te.woken()) != 2 {
		t.Fatal("woken by the user's own message in a task")
	}
}

func TestTaskWaitsForApprovalAndFreesItsPlace(t *testing.T) {
	t.Parallel()
	te := newTaskEnv(t, map[string]engine.TaskStart{"split": {Specs: prompts("a ASK", "b WAIT", "c WAIT", "d WAIT", "e WAIT")}}, nil)
	b := te.bot("ada", taskPerms)
	te.say(b, "split")
	te.waitFor("waiting, fifth runs", func() bool { return te.states(b) == "waiting,running,running,running,running" })
	task := te.all(b)[0]
	if task.ApprovalID == nil {
		t.Fatal("no approval id")
	}
	ar, err := te.store.ApprovalRequest(te.ctx, *task.ApprovalID)
	if err != nil || ar.ThreadID != task.ThreadID {
		t.Fatalf("approval %+v %v", ar, err)
	}
	te.waitFor("the chat is idle", func() bool { return te.idle(b) })
	if _, err := te.appr.Decide(te.ctx, ar.ID, domain.DecisionAllowOnce, "", "test"); err != nil {
		t.Fatal(err)
	}
	te.waitFor("done", func() bool { return strings.HasPrefix(te.states(b), "done") })
	if r := domain.Deref(te.all(b)[0].Result); r != "permission y" {
		t.Fatalf("result %q", r)
	}
}

func TestTasksSurviveARestart(t *testing.T) {
	t.Parallel()
	te := newTaskEnv(t, map[string]engine.TaskStart{"split": {Specs: prompts("a WAIT", "b", "c WAIT", "d WAIT", "e WAIT", "f WAIT")}}, nil)
	b := te.bot("ada", taskPerms)
	te.say(b, "split")
	te.waitFor("running", func() bool {
		return te.states(b) == "running,done,running,running,running,queued" && te.crew.busy() == 4
	})
	te.restart(nil)
	te.waitFor("running again", func() bool {
		return te.states(b) == "running,done,running,running,running,queued" && te.crew.busy() == 4
	})
	if p := te.crew.jobs()[len(te.crew.jobs())-1]; !strings.Contains(p, "server restarted while you worked") {
		t.Fatalf("resume prompt %q", p)
	}
	te.crew.open()
	te.waitFor("wake", func() bool { return len(te.woken()) == 1 })
	te.settle()
	if w := te.woken(); len(w) != 1 || !strings.Contains(w[0], "result of b") {
		t.Fatalf("woken %q", w)
	}
}

func TestResultsThatWaitedSurviveARestart(t *testing.T) {
	t.Parallel()
	te := newTaskEnv(t, map[string]engine.TaskStart{"split": {Specs: prompts("a WAIT")}}, nil)
	b := te.bot("ada", taskPerms)
	te.say(b, "split")
	te.waitFor("running", func() bool { return te.crew.busy() == 1 })
	task := te.all(b)[0]
	te.eng.Stop()
	now := domain.Now()
	task.State, task.Result, task.FinishedAt = domain.TaskDone, domain.Ptr("found it"), &now
	if err := te.store.UpdateTask(te.ctx, task); err != nil {
		t.Fatal(err)
	}
	te.store.Close()
	te.start(t, nil)
	te.waitFor("wake", func() bool { return len(te.woken()) == 1 && strings.Contains(te.woken()[0], "found it") })
	te.waitFor("idle", func() bool { return te.idle(b) })
	te.restart(nil)
	te.settle()
	if len(te.woken()) != 1 {
		t.Fatal("woken again after the results were read")
	}
}

func TestTaskThatEndsWhileTheServerStopsIsNotRunAgain(t *testing.T) {
	t.Parallel()
	te := newTaskEnv(t, map[string]engine.TaskStart{"split": {Specs: prompts("a LASTMOMENT")}}, nil)
	b := te.bot("ada", taskPerms)
	te.say(b, "split")
	te.waitFor("running", func() bool { return te.crew.busy() == 1 && te.idle(b) })
	te.restart(nil)
	te.waitFor("wake", func() bool { return len(te.woken()) == 1 && te.idle(b) })
	te.settle()
	if n := len(te.crew.jobs()); n != 1 || te.states(b) != "done" || !strings.Contains(te.woken()[0], "done just in time") {
		t.Fatalf("ran %d times, %s, woken %q", n, te.states(b), te.woken())
	}
}

func TestResultsReadWhileTheServerStopsAreNotReadAgain(t *testing.T) {
	t.Parallel()
	te := newTaskEnv(t, map[string]engine.TaskStart{"split": {Specs: prompts("a SLOWREAD")}}, nil)
	b := te.bot("ada", taskPerms)
	te.say(b, "split")
	te.waitFor("wake", func() bool { return len(te.woken()) == 1 })
	te.restart(nil)
	te.settle()
	if len(te.woken()) != 1 || te.all(b)[0].DeliveredAt == nil {
		t.Fatalf("woken %d times", len(te.woken()))
	}
}

func TestCommandThatWaitedForApprovalAsksAgainAfterARestart(t *testing.T) {
	t.Parallel()
	te := newTaskEnv(t, map[string]engine.TaskStart{"split": {Specs: []domain.TaskSpec{{Title: "Mark", Command: "echo made"}}}}, nil)
	b := te.bot("ada", taskPerms)
	b.ApprovalPreset = domain.PresetCareful
	if err := te.store.UpdateBot(te.ctx, b.ID, func(x *domain.Bot) error { *x = b; return nil }); err != nil {
		t.Fatal(err)
	}
	te.say(b, "split")
	te.waitFor("waiting", func() bool { return te.states(b) == "waiting" && te.idle(b) })
	first := *te.all(b)[0].ApprovalID
	for range 5 {
		te.restart(nil)
		te.waitFor("waiting again", func() bool { return te.states(b) == "waiting" })
	}
	task := te.all(b)[0]
	if calls, _ := te.store.ItemsByKind(te.ctx, task.ThreadID, []domain.ItemKind{domain.KindToolCall}, 0, 50); len(calls) != 1 || calls[0].Status != domain.ItemStreaming {
		t.Fatalf("the waiting command: %+v", calls)
	}
	if *task.ApprovalID == first || len(te.woken()) != 0 {
		t.Fatalf("approval %s, woken %q", *task.ApprovalID, te.woken())
	}
	if _, err := te.appr.Decide(te.ctx, *task.ApprovalID, domain.DecisionAllowOnce, "", "test"); err != nil {
		t.Fatal(err)
	}
	te.waitFor("done", func() bool { return te.states(b) == "done" && len(te.woken()) == 1 })
	calls, err := te.store.ItemsByKind(te.ctx, task.ThreadID, []domain.ItemKind{domain.KindToolCall}, 0, 50)
	if err != nil || len(calls) != 1 || calls[0].Status != domain.ItemDone {
		t.Fatalf("the command stands %d times in its thread: %+v %v", len(calls), calls, err)
	}
}

func TestTaskGivenUpAfterManyRestarts(t *testing.T) {
	t.Parallel()
	te := newTaskEnv(t, map[string]engine.TaskStart{"split": {Specs: prompts("a WAIT")}}, nil)
	b := te.bot("ada", taskPerms)
	te.say(b, "split")
	te.waitFor("running", func() bool { return te.crew.busy() == 1 })
	for range 3 {
		te.restart(nil)
		te.waitFor("running", func() bool { return te.states(b) == "running" && te.crew.busy() == 1 })
	}
	te.restart(nil)
	te.waitFor("wake", func() bool { return len(te.woken()) == 1 })
	if te.states(b) != "failed" {
		t.Fatal(te.states(b))
	}
}

func TestRoutineRunWaitsForItsTasks(t *testing.T) {
	t.Parallel()
	s := &sink{}
	te := newTaskEnv(t, map[string]engine.TaskStart{"split": {Specs: prompts("a WAIT", "b WAIT")}}, s)
	b := te.bot("ada", taskPerms)
	r := domain.Routine{ID: domain.NewID(), BotID: b.ID, Name: "Morning", Prompt: "split", Notify: domain.NotifyAlways, Enabled: true, CreatedAt: domain.Now()}
	if err := te.store.CreateRoutine(te.ctx, r); err != nil {
		t.Fatal(err)
	}
	if err := te.eng.EnqueueRoutine(te.ctx, r, domain.RoutineRun{ID: "run1", RoutineID: r.ID, Trigger: domain.TriggerManual, ScheduledFor: domain.Now()}); err != nil {
		t.Fatal(err)
	}
	te.waitFor("running", func() bool { return te.crew.busy() == 2 && te.idle(b) })
	te.settle()
	if _, n := s.last(); n != 0 {
		t.Fatal("the run ended before its tasks")
	}
	te.restart(s)
	te.waitFor("running again", func() bool { return te.crew.busy() == 2 })
	te.crew.open()
	te.waitFor("run ended", func() bool { _, n := s.last(); return n == 1 })
	if f, _ := s.last(); f != "collected" {
		t.Fatalf("final %q", f)
	}
	if w := te.woken()[0]; !strings.Contains(w, `run of your routine "Morning"`) {
		t.Fatalf("wake %q", w)
	}
}

func TestStopRoutineRunStopsItsTasks(t *testing.T) {
	t.Parallel()
	s := &sink{}
	te := newTaskEnv(t, map[string]engine.TaskStart{"split": {Specs: prompts("a WAIT", "b WAIT")}}, s)
	b := te.bot("ada", taskPerms)
	r := domain.Routine{ID: domain.NewID(), BotID: b.ID, Name: "Morning", Prompt: "split", Enabled: true, CreatedAt: domain.Now()}
	_ = te.store.CreateRoutine(te.ctx, r)
	_ = te.eng.EnqueueRoutine(te.ctx, r, domain.RoutineRun{ID: "run1", RoutineID: r.ID, ScheduledFor: domain.Now()})
	te.waitFor("running", func() bool { return te.crew.busy() == 2 && te.idle(b) })
	if !te.eng.StopRoutineRun(te.ctx, b.ID, "run1") {
		t.Fatal("not stopped")
	}
	te.waitFor("stopped", func() bool { return te.states(b) == "stopped,stopped" })
	te.settle()
	if oks := s.ends(); len(oks) != 1 || oks[0] || len(te.woken()) != 0 {
		t.Fatalf("ends %v, woken %d", oks, len(te.woken()))
	}
}

func TestStopRoutineRunAsItsTurnEnds(t *testing.T) {
	t.Parallel()
	s := &sink{}
	te := newTaskEnv(t, map[string]engine.TaskStart{"split": {Specs: prompts("a WAIT", "b WAIT")}}, s)
	b := te.bot("ada", taskPerms)
	r := domain.Routine{ID: domain.NewID(), BotID: b.ID, Name: "Morning", Prompt: "split", Notify: domain.NotifyAlways, Enabled: true, CreatedAt: domain.Now()}
	if err := te.store.CreateRoutine(te.ctx, r); err != nil {
		t.Fatal(err)
	}
	var once sync.Once
	stop := func(msg string) {
		if msg != "engine: turn ended" {
			return
		}
		once.Do(func() {
			if !te.eng.StopRoutineRun(te.ctx, b.ID, "run1") {
				t.Error("not stopped")
			}
		})
	}
	te.heard.Store(&stop)
	if err := te.eng.EnqueueRoutine(te.ctx, r, domain.RoutineRun{ID: "run1", RoutineID: r.ID, Trigger: domain.TriggerManual, ScheduledFor: domain.Now()}); err != nil {
		t.Fatal(err)
	}
	te.waitFor("stopped", func() bool { return te.states(b) == "stopped,stopped" })
	te.settle()
	if oks := s.ends(); len(oks) != 1 || oks[0] || len(te.woken()) != 0 {
		t.Fatalf("ends %v, woken %d", oks, len(te.woken()))
	}
}

func TestStopRoutineRunAsShutdownCutsItsTurn(t *testing.T) {
	t.Parallel()
	s := &sink{}
	te := newTaskEnv(t, nil, s)
	b := te.bot("ada", taskPerms)
	r := domain.Routine{ID: domain.NewID(), BotID: b.ID, Name: "Morning", Prompt: "look HANG", Enabled: true, CreatedAt: domain.Now()}
	if err := te.store.CreateRoutine(te.ctx, r); err != nil {
		t.Fatal(err)
	}
	var once sync.Once
	held := false
	stop := func(msg string) {
		if msg == "engine: turn ended" {
			once.Do(func() { held = te.eng.StopRoutineRun(te.ctx, b.ID, "run1") })
		}
	}
	te.heard.Store(&stop)
	if err := te.eng.EnqueueRoutine(te.ctx, r, domain.RoutineRun{ID: "run1", RoutineID: r.ID, Trigger: domain.TriggerManual, ScheduledFor: domain.Now()}); err != nil {
		t.Fatal(err)
	}
	te.waitFor("working", func() bool { return len(te.crew.mains()) == 1 })
	te.eng.Stop()
	if _, n := s.last(); held && n == 0 {
		t.Fatal("the stop said that the turn ends the run, and nothing ended it")
	}
}

func TestBotGetsTheAnswerAfterTheTasks(t *testing.T) {
	t.Parallel()
	te := newTaskEnv(t, map[string]engine.TaskStart{"split": {Specs: prompts("a WAIT")}}, nil)
	a, b := te.bot("ada", taskPerms), te.bot("bob", taskPerms)
	if _, err := te.eng.SendBotMessage(te.ctx, a.ID, b.ID, "split", true); err != nil {
		t.Fatal(err)
	}
	te.waitFor("running", func() bool { return te.crew.busy() == 1 && te.idle(b) })
	te.settle()
	if n := count(te.items(a), domain.KindBotMessage); n != 1 {
		t.Fatalf("answered before the tasks ended: %d", n)
	}
	te.crew.open()
	te.waitFor("answer", func() bool { return count(te.items(a), domain.KindBotMessage) == 2 })
	items := te.items(a)
	for _, it := range items {
		if it.Kind == domain.KindBotMessage && domain.Deref(it.Author.ID) == b.ID && domain.Deref(it.Text) != "collected" {
			t.Fatalf("answer %q", domain.Deref(it.Text))
		}
	}
}

func TestTaskForAnotherBot(t *testing.T) {
	t.Parallel()
	te := newTaskEnv(t, map[string]engine.TaskStart{"split": {Specs: []domain.TaskSpec{{Title: "Ask Bob", Prompt: "a", Bot: "@bob"}}}}, nil)
	a, bob := te.bot("ada", taskPerms), te.bot("bob", taskPerms)
	te.say(a, "split")
	te.waitFor("wake", func() bool { return len(te.woken()) == 1 })
	task := te.all(a)[0]
	if task.WorkerID != bob.ID || len(te.items(bob)) != 0 {
		t.Fatalf("task %+v, bob's chat %v", task, kinds(te.items(bob)))
	}
	for _, r := range te.fake.Runtimes() {
		if c := r.Config(); fakeruntime.SessionOf(c).TaskID() != "" && (c.BotID != bob.ID || !strings.Contains(c.SystemPrompt, "@ada (Ada) gave it to you")) {
			t.Fatalf("session of %s", c.BotID)
		}
	}
	c := te.bot("cy", domain.BotPermissions{})
	if _, err := te.eng.StartTasks(te.ctx, engine.TaskStart{OwnerID: c.ID, Specs: []domain.TaskSpec{{Prompt: "x", Bot: "bob"}}}); !errors.Is(err, engine.ErrBadTask) {
		t.Fatalf("err %v", err)
	}
}

func TestDeletedBotEndsItsTasks(t *testing.T) {
	t.Parallel()
	te := newTaskEnv(t, map[string]engine.TaskStart{"split": {Specs: []domain.TaskSpec{{Title: "x", Prompt: "a WAIT", Bot: "bob"}}}}, nil)
	a, bob := te.bot("ada", taskPerms), te.bot("bob", taskPerms)
	te.say(a, "split")
	te.waitFor("running", func() bool { return te.crew.busy() == 1 })
	_ = te.store.DeleteBot(te.ctx, bob.ID, domain.Now(), domain.BotTrash{})
	te.eng.BotRemoved(te.ctx, bob.ID)
	te.waitFor("wake", func() bool { return len(te.woken()) == 1 })
	if ts := te.all(a); ts[0].State != domain.TaskFailed || !strings.Contains(domain.Deref(ts[0].Error), "deleted") {
		t.Fatalf("task %+v", ts[0])
	}
}

func TestUserStartsATask(t *testing.T) {
	t.Parallel()
	te := newTaskEnv(t, nil, nil)
	b := te.bot("ada", taskPerms)
	ts, err := te.eng.StartTasks(te.ctx, engine.TaskStart{OwnerID: b.ID, Specs: prompts("look it up"), ByUser: true})
	if err != nil {
		t.Fatal(err)
	}
	te.waitFor("done", func() bool { return te.states(b) == "done" })
	te.settle()
	if len(te.crew.mains()) != 0 {
		t.Fatal("the bot was woken")
	}
	ns, _ := te.store.Notifications(te.ctx, 10)
	if len(ns) != 1 || ns[0].Title != "Job 1" || domain.Deref(ns[0].ItemID) != ts[0].CardItemID {
		t.Fatalf("notifications %+v", ns)
	}
	te.say(b, "and?")
	te.waitFor("told", func() bool {
		m := te.crew.mains()
		return len(m) == 1 && strings.Contains(m[0], "result of look it up")
	})
}

func TestRetryTask(t *testing.T) {
	t.Parallel()
	te := newTaskEnv(t, map[string]engine.TaskStart{"split": {Specs: prompts("a FAIL")}}, nil)
	b := te.bot("ada", taskPerms)
	te.say(b, "split")
	te.waitFor("wake", func() bool { return len(te.woken()) == 1 && te.idle(b) })
	if _, err := te.eng.RetryTask(te.ctx, te.all(b)[0].ID); err != nil {
		t.Fatal(err)
	}
	te.waitFor("done and woken", func() bool { return te.states(b) == "done" && len(te.woken()) == 2 })
	if p := te.crew.jobs()[1]; !strings.Contains(p, "try this task again") {
		t.Fatalf("prompt %q", p)
	}
}

func TestTaskResultsInAGroup(t *testing.T) {
	t.Parallel()
	te := newTaskEnv(t, map[string]engine.TaskStart{"split": {Specs: prompts("a WAIT")}}, nil)
	a, b := te.bot("ada", taskPerms), te.bot("bob", taskPerms)
	g, err := te.groups.Create(te.ctx, domain.GroupInput{MemberIDs: []string{a.ID, b.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := te.eng.SendGroupMessage(te.ctx, g.ID, engine.MessageInput{Text: "@ada split"}); err != nil {
		t.Fatal(err)
	}
	te.waitFor("running", func() bool { return te.crew.busy() == 1 })
	te.crew.open()
	te.waitFor("answer in the group", func() bool {
		items, _, _ := te.store.ListItems(te.ctx, g.ThreadID, 0, 0, 100)
		for _, it := range items {
			if it.Kind == domain.KindAssistantMessage && domain.Deref(it.Text) == "collected" {
				return true
			}
		}
		return false
	})
	if n := len(te.items(a)); n != 0 {
		t.Fatalf("%d items in the bot's own chat", n)
	}
}

func TestCommandTask(t *testing.T) {
	t.Parallel()
	te := newTaskEnv(t, map[string]engine.TaskStart{"split": {Specs: []domain.TaskSpec{
		{Title: "Good", Command: "echo one; echo two; pwd > where"},
		{Title: "Bad", Command: "echo oops >&2; exit 3"},
		{Title: "Long", Command: "sleep 60 & sleep 60"}}}}, nil)
	b := te.bot("ada", taskPerms)
	b.ApprovalPreset = domain.PresetAutonomous
	if err := te.store.UpdateBot(te.ctx, b.ID, func(x *domain.Bot) error { *x = b; return nil }); err != nil {
		t.Fatal(err)
	}
	te.say(b, "split")
	te.waitFor("two ended", func() bool { return te.states(b) == "done,failed,running" })
	start := time.Now()
	if _, err := te.eng.StopTask(te.ctx, te.all(b)[2].ID, "bot"); err != nil {
		t.Fatal(err)
	}
	te.waitFor("wake", func() bool { return len(te.woken()) == 1 })
	if d := time.Since(start); d > 4*time.Second {
		t.Fatalf("stopping took %s", d)
	}
	ts := te.all(b)
	if domain.Deref(ts[0].Result) != "one\ntwo" || ts[0].ExitCode == nil || *ts[0].ExitCode != 0 {
		t.Fatalf("good %+v", ts[0])
	}
	if ts[1].ExitCode == nil || *ts[1].ExitCode != 3 || !strings.Contains(domain.Deref(ts[1].Result), "oops") {
		t.Fatalf("bad %+v", ts[1])
	}
	home := files.New(te.dir).HomeDir("ada")
	if raw, err := os.ReadFile(filepath.Join(home, "where")); err != nil || strings.TrimSpace(string(raw)) != home {
		t.Fatalf("ran in %q %v", raw, err)
	}
	if raw, _ := os.ReadFile(filepath.Join(home, "tasks", ts[0].ID, "output.log")); string(raw) != "one\ntwo\n" {
		t.Fatalf("log %q", raw)
	}
}

func TestTaskEventsNeverLookOlder(t *testing.T) {
	t.Parallel()
	te := newTaskEnv(t, map[string]engine.TaskStart{"split": {Specs: []domain.TaskSpec{{Title: "Count", Command: "for i in 1 2 3; do echo step $i; sleep 1.1; done"}}}}, nil)
	b := te.bot("ada", taskPerms)
	b.ApprovalPreset = domain.PresetAutonomous
	if err := te.store.UpdateBot(te.ctx, b.ID, func(x *domain.Bot) error { *x = b; return nil }); err != nil {
		t.Fatal(err)
	}
	sub, _, _, _ := te.bus.Subscribe(0, 4096)
	defer sub.Close()
	te.say(b, "split")
	te.waitFor("done", func() bool { return te.states(b) == "done" })
	var last domain.Task
	steps := 0
	for {
		select {
		case ev := <-sub.C:
			if ev.Type != events.TypeTaskUpdated {
				continue
			}
			var cur domain.Task
			if err := json.Unmarshal(ev.Data, &cur); err != nil {
				t.Fatal(err)
			}
			if cur.UpdatedAt.Before(last.UpdatedAt) {
				t.Fatalf("%s after %s (%s)", cur.UpdatedAt, last.UpdatedAt, cur.Activity)
			}
			if strings.HasPrefix(cur.Activity, "step") && cur.Activity != last.Activity {
				steps++
			}
			last = cur
			continue
		default:
		}
		break
	}
	if steps < 2 {
		t.Fatalf("%d live steps", steps)
	}
}

func TestTaskValidation(t *testing.T) {
	t.Parallel()
	te := newTaskEnv(t, nil, nil)
	b := te.bot("ada", domain.BotPermissions{MessageBots: true})
	many := make([]domain.TaskSpec, domain.TaskMaxPerCall+1)
	for name, specs := range map[string][]domain.TaskSpec{
		"none": nil, "many": many, "empty": {{Title: "x"}}, "both": {{Prompt: "a", Command: "b"}},
		"no shell": {{Command: "ls"}}, "no bot": {{Prompt: "a", Bot: "zed"}},
		"brain":   {{Prompt: "a", Brain: &domain.Brain{Kind: "acp", AgentID: "nope"}}},
		"context": {{Prompt: "a", Context: "everything"}},
	} {
		if _, err := te.eng.StartTasks(te.ctx, engine.TaskStart{OwnerID: b.ID, Specs: specs}); !errors.Is(err, engine.ErrBadTask) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if len(te.all(b)) != 0 {
		t.Fatal("a refused batch left tasks behind")
	}
}

func TestDeleteTask(t *testing.T) {
	t.Parallel()
	te := newTaskEnv(t, map[string]engine.TaskStart{"split": {Specs: prompts("a WAIT", "b WAIT")}}, nil)
	b := te.bot("ada", taskPerms)
	te.say(b, "split")
	te.waitFor("running", func() bool { return te.crew.busy() == 2 })
	id := te.all(b)[0].ID
	if err := te.eng.DeleteTask(te.ctx, id); err != nil {
		t.Fatal(err)
	}
	if _, err := te.store.Task(te.ctx, id); !errors.Is(err, store.ErrNotFound) {
		t.Fatal(err)
	}
	te.crew.open()
	te.waitFor("wake for the other", func() bool { return len(te.woken()) == 1 })
}

func TestTaskMessageComesOnceWithItsQuotes(t *testing.T) {
	t.Parallel()
	te := newTaskEnv(t, map[string]engine.TaskStart{"split": {Specs: prompts("a")}}, nil)
	b := te.bot("ada", taskPerms)
	te.say(b, "split")
	te.waitFor("wake", func() bool { return len(te.woken()) == 1 && te.idle(b) })
	task := te.all(b)[0]
	m := engine.MessageInput{Text: "look at this", ClientID: "c-1",
		Quotes: []engine.QuoteInput{{File: &domain.QuotedFile{Root: "shared", Path: "/plan.txt", FromLine: 4, ToLine: 5}, Quote: "walk 4 km", Comment: "too far"}}}
	first, err := te.eng.MessageTask(te.ctx, "", task.ID, m)
	if err != nil {
		t.Fatal(err)
	}
	again, err := te.eng.MessageTask(te.ctx, "", task.ID, m)
	if err != nil || again.ID != first.ID {
		t.Fatalf("second send: %q, want %q (%v)", again.ID, first.ID, err)
	}
	te.waitFor("answered", func() bool { return len(te.crew.jobs()) == 2 && te.states(b) == "done" })
	te.settle()
	jobs := te.crew.jobs()
	if len(jobs) != 2 || !strings.Contains(jobs[1], "walk 4 km") || !strings.Contains(jobs[1], "too far") {
		t.Fatalf("turns %q", jobs)
	}
	if _, err := te.eng.MessageTask(te.ctx, "", task.ID, engine.MessageInput{Quotes: m.Quotes}); err != nil {
		t.Fatal(err)
	}
	if _, err := te.eng.MessageTask(te.ctx, "", task.ID, engine.MessageInput{Text: " "}); err == nil {
		t.Fatal("an empty message was taken")
	}
}

func TestEndedTaskIsToldAgainAfterAFailedTurn(t *testing.T) {
	t.Parallel()
	te := newTaskEnv(t, nil, nil)
	b := te.bot("ada", taskPerms)
	if _, err := te.eng.StartTasks(te.ctx, engine.TaskStart{OwnerID: b.ID, Specs: prompts("look it up"), ByUser: true}); err != nil {
		t.Fatal(err)
	}
	te.waitFor("done", func() bool { return te.states(b) == "done" })
	told := func() bool {
		m := te.crew.mains()
		return strings.Contains(m[len(m)-1], "result of look it up")
	}
	te.say(b, "BREAK")
	te.waitFor("the error", func() bool {
		return count(te.items(b), domain.KindError) == 1 && te.eng.StatusOf(b).CurrentTurnID == nil
	})
	if !told() {
		t.Fatalf("not told: %q", te.crew.mains())
	}
	te.talk(b, "and?")
	if !told() {
		t.Fatalf("the turn after the failed one does not know of the task: %q", te.crew.mains())
	}
	te.talk(b, "thanks")
	if told() {
		t.Fatal("told again after a turn that has read it")
	}
}

func TestSecondResultDuringATurnIsToldToTheNextOne(t *testing.T) {
	t.Parallel()
	te := newTaskEnv(t, nil, nil)
	b := te.bot("ada", taskPerms)
	ts, err := te.eng.StartTasks(te.ctx, engine.TaskStart{OwnerID: b.ID, Specs: prompts("look it up"), ByUser: true})
	if err != nil {
		t.Fatal(err)
	}
	te.waitFor("done", func() bool { return te.states(b) == "done" })
	te.say(b, "LISTEN")
	te.waitFor("the turn", func() bool { return len(te.crew.mains()) == 1 })
	if _, err := te.eng.MessageTask(te.ctx, "", ts[0].ID, engine.MessageInput{Text: "count it"}); err != nil {
		t.Fatal(err)
	}
	te.waitFor("done again", func() bool { return te.states(b) == "done" && len(te.crew.jobs()) == 2 })
	te.crew.open()
	te.waitFor("the end of the turn", func() bool { return te.idle(b) })
	te.talk(b, "and?")
	if m := te.crew.mains(); !strings.Contains(m[0], "result of look it up") || !strings.Contains(m[1], "result of count it") {
		t.Fatalf("the second result is not told: %q", m)
	}
}

func TestAWholeResultIsNotCalledCut(t *testing.T) {
	t.Parallel()
	te := newTaskEnv(t, map[string]engine.TaskStart{"split": {Specs: prompts(strings.Repeat("ж", 5000))}}, nil)
	b := te.bot("ada", taskPerms)
	te.say(b, "split")
	te.waitFor("wake", func() bool { return len(te.woken()) == 1 })
	if w := te.woken()[0]; strings.Contains(w, "(cut;") || !strings.Contains(w, strings.Repeat("ж", 5000)) {
		t.Fatal("a result of 5000 letters is said to be cut")
	}
}

func TestTaskMessageThatCannotBeSavedIsAnError(t *testing.T) {
	t.Parallel()
	te := newTaskEnv(t, nil, nil)
	b := te.bot("ada", taskPerms)
	start := func() ([]domain.Task, error) {
		return te.eng.StartTasks(te.ctx, engine.TaskStart{OwnerID: b.ID, Specs: prompts("look it up", "count it"), ByUser: true})
	}
	ts, err := start()
	if err != nil {
		t.Fatal(err)
	}
	te.waitFor("done", func() bool { return te.states(b) == "done,done" })
	te.inStore("CREATE TRIGGER refuse BEFORE INSERT ON items WHEN NEW.kind = 'user_message' AND NEW.text <> 'look it up' BEGIN SELECT RAISE(ABORT, 'disk full'); END")
	if it, err := te.eng.MessageTask(te.ctx, "", ts[0].ID, engine.MessageInput{Text: "and more"}); err == nil {
		t.Errorf("sent as %+v", it)
	}
	if more, err := start(); err == nil {
		t.Errorf("started without their prompts: %+v", more)
	}
	if n := len(te.crew.jobs()); n != 2 || te.states(b) != "done,done" {
		t.Errorf("%d turns, tasks %s", n, te.states(b))
	}
}

func TestTaskWhoseMessagesCannotBeReadFails(t *testing.T) {
	t.Parallel()
	te := newTaskEnv(t, nil, nil)
	b := te.bot("ada", taskPerms)
	ts, err := te.eng.StartTasks(te.ctx, engine.TaskStart{OwnerID: b.ID, Specs: prompts("look it up"), ByUser: true})
	if err != nil {
		t.Fatal(err)
	}
	te.waitFor("done", func() bool { return te.states(b) == "done" })
	te.inStore("UPDATE items SET created_at = 'unreadable' WHERE thread_id = '" + ts[0].ThreadID + "' AND kind = 'user_message'")
	if _, err := te.eng.RetryTask(te.ctx, ts[0].ID); err != nil {
		t.Fatal(err)
	}
	te.waitFor("ended", func() bool { return te.states(b) == "failed" || len(te.crew.jobs()) > 1 })
	if jobs := te.crew.jobs(); len(jobs) != 1 {
		t.Fatalf("it ran with %q", jobs[1])
	}
}

type lockedLog struct {
	mu sync.Mutex
	b  strings.Builder
}

func (l *lockedLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func TestTheLogSaysThatWorkRunsAndNeverWhatItIs(t *testing.T) {
	t.Parallel()
	log := &lockedLog{}
	script := func(_ context.Context, r *fakeruntime.Runtime, _ runtime.PromptRequest) (runtime.TurnResult, error) {
		r.Say("XYZZY answer")
		return runtime.TurnResult{StopReason: runtime.StopEndTurn, FinalText: "XYZZY answer"}, nil
	}
	e := newEnvWith(t, script, nil, func(_ string, d *engine.Deps) {
		d.Log = slog.New(slog.NewTextHandler(log, &slog.HandlerOptions{Level: slog.LevelDebug}))
	})
	b := e.bot("ada", taskPerms)
	e.talk(b, "XYZZY question")
	if _, err := e.eng.StartTasks(e.ctx, engine.TaskStart{OwnerID: b.ID, Specs: []domain.TaskSpec{{Title: "XYZZY title", Prompt: "XYZZY prompt"}}}); err != nil {
		t.Fatal(err)
	}
	e.waitFor("the end of the task in the log", func() bool { return strings.Contains(log.String(), "engine: task ended") })
	for _, want := range []string{"engine: turn started", "engine: turn ended", "engine: task started"} {
		if !strings.Contains(log.String(), want) {
			t.Errorf("the log misses %q", want)
		}
	}
	if strings.Contains(log.String(), "XYZZY") {
		t.Errorf("the log holds what the work is about:\n%s", log)
	}
}
