package engine_test

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"acorn/internal/acp"
	"acorn/internal/approvals"
	"acorn/internal/auth"
	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/engine/fakeruntime"
	"acorn/internal/events"
	"acorn/internal/files"
	"acorn/internal/memory"
	"acorn/internal/native"
	"acorn/internal/routines"
	"acorn/internal/runtime"
	"acorn/internal/store"
	"acorn/internal/threads"
)

// srv is a server that can be stopped and started again on the same data.
type srv struct {
	*env
	dir      string
	routines *routines.Service
}

func startSrv(t *testing.T, dir string, script fakeruntime.Script, cfg func(*engine.Config), prep func(*srv)) *srv {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(dir, "a.db"), store.NewDevSealer())
	if err != nil {
		t.Fatal(err)
	}
	bus := events.NewBus(8192)
	w := threads.New(st, bus)
	appr := approvals.New(st, bus, w, nil)
	appr.DefaultTimeout = 5 * time.Second
	s := &srv{dir: dir, env: &env{t: t, ctx: ctx, store: st, bus: bus, appr: appr,
		fake:  &fakeruntime.Factory{Kind: "acp", AgentID: "fake", Script: script, SummaryText: "SUMMARY FROM OLD BRAIN", Resume: true, SetModelOK: true},
		other: &fakeruntime.Factory{Kind: "api", AgentID: "other"}}}
	s.routines = routines.New(st, bus, nil, nil)
	c := engine.Config{BaseURL: "http://127.0.0.1:7777", CancelGrace: time.Second, ResumeDelay: 20 * time.Millisecond, ResumeStart: 10 * time.Millisecond}
	if cfg != nil {
		cfg(&c)
	}
	s.eng = engine.New(engine.Deps{Store: st, Bus: bus, Writer: w, Approvals: appr, Memory: memory.New(st), Files: files.New(dir),
		Tokens: auth.NewBotTokens([]byte("k"), st), Routines: s.routines}, c)
	s.routines.SetEnqueuer(s.eng)
	s.eng.Register(s.fake)
	s.eng.Register(s.other)
	if prep != nil {
		prep(s)
	}
	if err := s.eng.Start(ctx); err != nil {
		t.Fatal(err)
	}
	return s
}

func (s *srv) stop() { s.eng.Stop(); s.store.Close() }

func newSrv(t *testing.T, script fakeruntime.Script, cfg func(*engine.Config)) *srv {
	s := startSrv(t, t.TempDir(), script, cfg, nil)
	t.Cleanup(s.stop)
	return s
}

func (e *env) say(b domain.Bot, text string) {
	e.t.Helper()
	if _, err := e.eng.SendUserMessage(e.ctx, b.ID, engine.MessageInput{Text: text}); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) last(b domain.Bot, kind string) domain.Item {
	e.t.Helper()
	items := e.items(b)
	for i := len(items) - 1; i >= 0; i-- {
		if items[i].Kind == kind {
			return items[i]
		}
	}
	e.t.Fatalf("no %s in %v", kind, kinds(items))
	return domain.Item{}
}

func recovery(t *testing.T, it domain.Item) domain.Recovery {
	t.Helper()
	var d domain.ErrorData
	if err := json.Unmarshal(it.Data, &d); err != nil || d.Recovery == nil {
		t.Fatalf("no recovery in %s", it.Data)
	}
	return *d.Recovery
}

func quotaError(reset time.Time) error {
	data := `{}`
	if !reset.IsZero() {
		data = `{"resetsAt":"` + reset.UTC().Format(time.RFC3339Nano) + `"}`
	}
	return &acp.RPCError{Code: acp.CodeQuota, Message: "You've hit your session limit", Data: json.RawMessage(data)}
}

// mailThenFail sends a mail (once) and fails; later turns echo.
func mailThenFail(err error) (fakeruntime.Script, *atomic.Int32) {
	var n atomic.Int32
	return func(ctx context.Context, r *fakeruntime.Runtime, req runtime.PromptRequest) (runtime.TurnResult, error) {
		if n.Add(1) == 1 {
			r.Host().Emit(runtime.ToolCall{ID: "1", Title: "Read notes", Kind: "read", Status: "completed", Output: "some notes"})
			r.Host().Emit(runtime.ToolCall{ID: "2", Title: "Send mail to Bob", Kind: "mcp", Server: "mail", Tool: "send_mail", Status: "completed", Output: "sent"})
			return runtime.TurnResult{}, err
		}
		return fakeruntime.Echo(ctx, r, req)
	}, &n
}

func TestTryAgainGoesOnWhereItStopped(t *testing.T) {
	script, turns := mailThenFail(errors.New("boom"))
	s := newSrv(t, script, nil)
	b := s.bot("ada", domain.BotPermissions{})
	s.say(b, "mail Bob, then tell me")
	s.waitFor("error", func() bool { return count(s.items(b), domain.KindError) == 1 })
	it := s.last(b, domain.KindError)
	r := recovery(t, it)
	if !r.CanRetry || r.State != domain.RecoveryOpen || r.Cause != domain.CauseUnknown || r.Ran != 1 || len(r.Actions) != 1 || r.Actions[0] != "Send mail to Bob" {
		t.Fatalf("recovery %+v", r)
	}
	if _, err := s.eng.RetryTurn(s.ctx, it.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.eng.RetryTurn(s.ctx, it.ID); !errors.Is(err, engine.ErrRetried) {
		t.Fatalf("second try: %v", err)
	}
	s.waitFor("answer", func() bool { return count(s.items(b), domain.KindTurnSummary) == 1 && s.idle(b) })
	if turns.Load() != 2 {
		t.Fatalf("%d turns", turns.Load())
	}
	ps := s.fake.Last().Prompts()
	p := fakeruntime.PromptText(ps[len(ps)-1])
	for _, want := range []string{"Go on where it stopped", "Send mail to Bob: completed. Output: sent", "Do not do them again", "mail Bob, then tell me"} {
		if !strings.Contains(p, want) {
			t.Errorf("prompt lacks %q:\n%s", want, p)
		}
	}
	if got := recovery(t, s.last(b, domain.KindError)); got.State != domain.RecoveryResumed {
		t.Fatalf("state %s", got.State)
	}
	if n := count(s.items(b), domain.KindUserMessage); n != 1 {
		t.Fatalf("%d user messages", n)
	}
}

func TestErrorCauses(t *testing.T) {
	reset := time.Now().Add(time.Hour).Truncate(time.Second)
	for name, c := range map[string]struct {
		err   error
		cause string
		reset bool
	}{
		"plan limit":      {quotaError(reset), domain.CauseLimit, true},
		"limit, no reset": {quotaError(time.Time{}), domain.CauseLimit, false},
		"old reset":       {quotaError(time.Now().Add(-time.Hour)), domain.CauseLimit, false},
		"claude burst":    {&acp.RPCError{Code: acp.CodeInternalError, Message: "Internal error", Data: json.RawMessage(`{"errorKind":"rate_limit"}`)}, domain.CauseDown, false},
		"api credit":      {&native.APIError{Status: 429, Code: "insufficient_quota", Message: "You exceeded your current quota"}, domain.CauseLimit, false},
		"api burst":       {&native.APIError{Status: 429, Message: "slow down"}, domain.CauseDown, false},
		"api key":         {&native.APIError{Status: 401, Message: "invalid x-api-key"}, domain.CauseKey, false},
		"api model":       {&native.APIError{Status: 404, Message: "model: nope"}, domain.CauseModel, false},
		"overloaded":      {&native.APIError{Status: 529, Message: "overloaded"}, domain.CauseDown, false},
		"process gone":    {acp.ErrClosed, domain.CauseDown, false},
		"something else":  {errors.New("the tool list is invalid"), domain.CauseUnknown, false},
	} {
		t.Run(name, func(t *testing.T) {
			s := newSrv(t, func(ctx context.Context, r *fakeruntime.Runtime, req runtime.PromptRequest) (runtime.TurnResult, error) {
				return runtime.TurnResult{}, c.err
			}, nil)
			b := s.bot("ada", domain.BotPermissions{})
			s.say(b, "hi")
			s.waitFor("error", func() bool { return count(s.items(b), domain.KindError) == 1 })
			r := recovery(t, s.last(b, domain.KindError))
			if r.Cause != c.cause || (r.ResetsAt != nil) != c.reset {
				t.Fatalf("got %s, reset %v", r.Cause, r.ResetsAt)
			}
			if c.reset && !r.ResetsAt.Equal(reset) {
				t.Fatalf("reset %v, want %v", r.ResetsAt, reset)
			}
		})
	}
}

func TestResumeAtResetHappensOnceAndSurvivesARestart(t *testing.T) {
	dir := t.TempDir()
	reset := time.Now().Add(3 * time.Second)
	script, _ := mailThenFail(quotaError(reset))
	s := startSrv(t, dir, script, nil, nil)
	b := s.bot("ada", domain.BotPermissions{})
	s.say(b, "work")
	s.waitFor("error", func() bool { return count(s.items(b), domain.KindError) == 1 })
	it := s.last(b, domain.KindError)
	if r := recovery(t, it); r.State != domain.RecoveryOpen || r.Source.Name == "" {
		t.Fatalf("%+v", r)
	}
	on, err := s.eng.SetAutoResume(s.ctx, it.ID, true)
	if err != nil || recovery(t, on).State != domain.RecoveryWaiting || recovery(t, on).ResumeAt == nil {
		t.Fatalf("%v %s", err, on.Data)
	}
	off, _ := s.eng.SetAutoResume(s.ctx, it.ID, false)
	if recovery(t, off).State != domain.RecoveryOpen {
		t.Fatalf("off: %s", off.Data)
	}
	if _, err := s.eng.SetAutoResume(s.ctx, it.ID, true); err != nil {
		t.Fatal(err)
	}
	s.stop()

	var n atomic.Int32
	s = startSrv(t, dir, func(ctx context.Context, r *fakeruntime.Runtime, req runtime.PromptRequest) (runtime.TurnResult, error) {
		n.Add(1)
		return fakeruntime.Echo(ctx, r, req)
	}, nil, nil)
	defer func() { s.stop() }()
	if n.Load() != 0 {
		t.Fatal("went on before the reset")
	}
	s.waitFor("resumed", func() bool { return count(s.items(b), domain.KindTurnSummary) == 1 && s.idle(b) })
	if time.Now().Before(reset) {
		t.Fatal("went on before the reset")
	}
	time.Sleep(100 * time.Millisecond)
	if n.Load() != 1 {
		t.Fatalf("ran %d times", n.Load())
	}
	if recovery(t, s.last(b, domain.KindError)).State != domain.RecoveryResumed {
		t.Fatal("not marked as resumed")
	}
	if sys := s.last(b, domain.KindSystem); !strings.Contains(*sys.Text, "limit is over") {
		t.Fatalf("no line about it: %s", *sys.Text)
	}
	// A third start does nothing more.
	s.stop()
	s = startSrv(t, dir, func(ctx context.Context, r *fakeruntime.Runtime, req runtime.PromptRequest) (runtime.TurnResult, error) {
		n.Add(1)
		return runtime.TurnResult{}, nil
	}, nil, nil)
	time.Sleep(100 * time.Millisecond)
	if n.Load() != 1 {
		t.Fatalf("ran again after a restart (%d)", n.Load())
	}
}

func TestAutoResumeSetting(t *testing.T) {
	var n atomic.Int32
	s := newSrv(t, func(ctx context.Context, r *fakeruntime.Runtime, req runtime.PromptRequest) (runtime.TurnResult, error) {
		if n.Add(1) == 1 {
			return runtime.TurnResult{}, quotaError(time.Now().Add(time.Second))
		}
		return fakeruntime.Echo(ctx, r, req)
	}, nil)
	if err := s.eng.SetTurnSettings(s.ctx, domain.TurnSettings{AutoResume: true}); err != nil {
		t.Fatal(err)
	}
	b := s.bot("ada", domain.BotPermissions{})
	s.say(b, "work")
	s.waitFor("resumed", func() bool { return count(s.items(b), domain.KindTurnSummary) == 1 })
}

// cutOff runs a turn that never ends and stops the server in it.
func cutOff(t *testing.T, dir string, tool runtime.ToolCall) domain.Bot {
	t.Helper()
	s := startSrv(t, dir, func(ctx context.Context, r *fakeruntime.Runtime, req runtime.PromptRequest) (runtime.TurnResult, error) {
		r.Say("I start.")
		r.Host().Emit(runtime.ToolCall{ID: "0", Title: "Send mail to Bob", Kind: "mcp", Server: "mail", Tool: "send_mail", Status: "completed", Output: "sent"})
		r.Host().Emit(tool)
		<-ctx.Done()
		if tool.Status == "in_progress" {
			// Claude does this: what the stop killed is reported as failed.
			r.Host().Emit(runtime.ToolCall{ID: tool.ID, Status: "failed", Output: "killed"})
		}
		return runtime.TurnResult{}, ctx.Err()
	}, nil, nil)
	b := s.bot("ada", domain.BotPermissions{})
	s.say(b, "do the work")
	s.waitFor("tools", func() bool { return count(s.items(b), domain.KindToolCall) == 2 })
	s.stop()
	return b
}

func TestTurnGoesOnAfterRestart(t *testing.T) {
	dir := t.TempDir()
	b := cutOff(t, dir, runtime.ToolCall{ID: "1", Title: "Read notes", Kind: "read", Status: "in_progress"})
	s := startSrv(t, dir, fakeruntime.Echo, nil, nil)
	defer s.stop()
	s.waitFor("answer", func() bool { return count(s.items(b), domain.KindTurnSummary) == 1 })
	if sys := s.last(b, domain.KindSystem); !strings.Contains(*sys.Text, "The server restarted") || !strings.Contains(*sys.Text, "One action") {
		t.Fatalf("line %q", *sys.Text)
	}
	p := fakeruntime.PromptText(s.fake.Last().Prompts()[0])
	if !strings.Contains(p, "Send mail to Bob: completed") || !strings.Contains(p, "do the work") {
		t.Fatalf("prompt:\n%s", p)
	}
	if count(s.items(b), domain.KindError) != 0 {
		t.Fatal("an error card although it went on")
	}
}

func TestUnclearActionAsksAfterRestart(t *testing.T) {
	dir := t.TempDir()
	b := cutOff(t, dir, runtime.ToolCall{ID: "1", Title: "Pay the bill", Kind: "mcp", Server: "bank", Tool: "pay", Status: "in_progress"})
	s := startSrv(t, dir, fakeruntime.Echo, nil, nil)
	defer s.stop()
	s.waitFor("card", func() bool { return count(s.items(b), domain.KindError) == 1 })
	time.Sleep(50 * time.Millisecond)
	if len(s.fake.Runtimes()) != 0 {
		t.Fatal("went on although it is not known whether the bill was paid")
	}
	it := s.last(b, domain.KindError)
	r := recovery(t, it)
	if r.Cause != domain.CauseInterrupted || !r.CanRetry || len(r.Unclear) != 1 || r.Unclear[0] != "Pay the bill" || r.Ran != 1 {
		t.Fatalf("%+v", r)
	}
	if _, err := s.eng.RetryTurn(s.ctx, it.ID); err != nil {
		t.Fatal(err)
	}
	s.waitFor("answer", func() bool { return count(s.items(b), domain.KindTurnSummary) == 1 })
	if p := fakeruntime.PromptText(s.fake.Last().Prompts()[0]); !strings.Contains(p, "not known whether they took effect") || !strings.Contains(p, "- Pay the bill") {
		t.Fatalf("prompt:\n%s", p)
	}
}

func TestSecondRestartDoesNotLoop(t *testing.T) {
	dir := t.TempDir()
	b := cutOff(t, dir, runtime.ToolCall{ID: "1", Title: "Read notes", Kind: "read", Status: "completed"})
	s := startSrv(t, dir, func(ctx context.Context, r *fakeruntime.Runtime, req runtime.PromptRequest) (runtime.TurnResult, error) {
		r.Say("again")
		<-ctx.Done()
		return runtime.TurnResult{}, ctx.Err()
	}, nil, nil)
	s.waitFor("second turn", func() bool {
		return s.eng.CurrentTurn(b.ID) != "" && len(s.fake.Runtimes()) == 1 && len(s.fake.Last().Prompts()) == 1
	})
	s.stop()
	s = startSrv(t, dir, fakeruntime.Echo, nil, nil)
	defer s.stop()
	s.waitFor("card", func() bool { return count(s.items(b), domain.KindError) == 1 })
	if r := recovery(t, s.last(b, domain.KindError)); len(r.Turns) != 2 || r.Ran != 1 {
		t.Fatalf("%+v", r)
	}
	if len(s.fake.Runtimes()) != 0 {
		t.Fatal("went on a second time by itself")
	}
}

func TestRetryInGroupAndRoutine(t *testing.T) {
	var fail atomic.Bool
	fail.Store(true)
	s := newSrv(t, func(ctx context.Context, r *fakeruntime.Runtime, req runtime.PromptRequest) (runtime.TurnResult, error) {
		if fail.Load() {
			return runtime.TurnResult{}, errors.New("boom")
		}
		return fakeruntime.Echo(ctx, r, req)
	}, nil)
	a, b := s.bot("ada", domain.BotPermissions{}), s.bot("bea", domain.BotPermissions{})
	g, err := s.eng.CreateGroup(s.ctx, domain.GroupInput{Name: domain.Ptr("Team"), MemberIDs: []string{a.ID, b.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.eng.SendGroupMessage(s.ctx, g.ID, engine.MessageInput{Text: "hello"}); err != nil {
		t.Fatal(err)
	}
	inGroup := domain.Bot{ThreadID: g.ThreadID}
	s.waitFor("group error", func() bool { return count(s.items(inGroup), domain.KindError) == 1 })
	rt, err := s.routines.Create(s.ctx, domain.RoutineInput{BotID: b.ID, Name: "News", Prompt: "Read the news",
		Schedule: domain.Schedule{Type: "interval", EverySeconds: 86400}}, "user")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.routines.RunNow(s.ctx, rt.ID); err != nil {
		t.Fatal(err)
	}
	s.waitFor("routine error", func() bool { return count(s.items(b), domain.KindError) == 1 })
	fail.Store(false)
	if _, err := s.eng.RetryTurn(s.ctx, s.last(inGroup, domain.KindError).ID); err != nil {
		t.Fatal(err)
	}
	r := recovery(t, s.last(b, domain.KindError))
	if r.Routine == nil || r.Routine.Name != "News" {
		t.Fatalf("%+v", r)
	}
	if _, err := s.eng.RetryTurn(s.ctx, s.last(b, domain.KindError).ID); err != nil {
		t.Fatal(err)
	}
	s.waitFor("group answer", func() bool { return count(s.items(inGroup), domain.KindTurnSummary) == 1 })
	s.waitFor("routine answer", func() bool { return count(s.items(b), domain.KindTurnSummary) == 1 })
	runs, _ := s.routines.Runs(s.ctx, rt.ID)
	if len(runs) != 2 {
		t.Fatalf("%d runs", len(runs))
	}
	if p := *s.last(b, domain.KindAssistantMessage).Text; !strings.Contains(p, "Go on where it stopped") || !strings.Contains(p, "Read the news") {
		t.Fatalf("prompt %s", p)
	}
}

// "Try again" on a routine run that still waits for the bot when the server
// stops: it runs once after the restart and knows what it did before.
func TestRetriedRunThatWaitsSurvivesARestartOnce(t *testing.T) {
	dir := t.TempDir()
	var news atomic.Int32
	s := startSrv(t, dir, func(ctx context.Context, r *fakeruntime.Runtime, req runtime.PromptRequest) (runtime.TurnResult, error) {
		if strings.Contains(fakeruntime.PromptText(req), "Read the news") {
			r.Host().Emit(runtime.ToolCall{ID: "2", Title: "Send mail to Bob", Kind: "mcp", Server: "mail", Tool: "send_mail", Status: "completed", Output: "sent"})
			return runtime.TurnResult{}, errors.New("boom")
		}
		<-ctx.Done()
		return runtime.TurnResult{}, ctx.Err()
	}, nil, nil)
	b := s.bot("ada", domain.BotPermissions{})
	rt, err := s.routines.Create(s.ctx, domain.RoutineInput{BotID: b.ID, Name: "News", Prompt: "Read the news",
		Schedule: domain.Schedule{Type: "interval", EverySeconds: 86400}}, "user")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.routines.RunNow(s.ctx, rt.ID); err != nil {
		t.Fatal(err)
	}
	s.waitFor("routine error", func() bool { return count(s.items(b), domain.KindError) == 1 })
	s.say(b, "something long")
	if _, err := s.eng.RetryTurn(s.ctx, s.last(b, domain.KindError).ID); err != nil {
		t.Fatal(err)
	}
	s.stop()

	s = startSrv(t, dir, func(ctx context.Context, r *fakeruntime.Runtime, req runtime.PromptRequest) (runtime.TurnResult, error) {
		if p := fakeruntime.PromptText(req); strings.Contains(p, "Read the news") {
			news.Add(1)
			if !strings.Contains(p, "Send mail to Bob: completed") {
				t.Errorf("the run does not know what it did: %s", p)
			}
		}
		return fakeruntime.Echo(ctx, r, req)
	}, nil, nil)
	defer s.stop()
	s.waitFor("both turns", func() bool { return count(s.items(b), domain.KindTurnSummary) >= 2 && s.idle(b) })
	time.Sleep(200 * time.Millisecond) // a second start would come from the resume loop
	if n := news.Load(); n != 1 {
		t.Fatalf("the routine ran %d times after the restart", n)
	}
	if runs, _ := s.routines.Runs(s.ctx, rt.ID); len(runs) != 2 {
		t.Fatalf("%d runs", len(runs))
	}
	if r := recovery(t, s.last(b, domain.KindError)); r.State != domain.RecoveryResumed {
		t.Fatalf("state %s", r.State)
	}
}
