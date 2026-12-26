package engine_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"acorn/internal/acp"
	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/engine/fakeruntime"
	"acorn/internal/native"
	"acorn/internal/runtime"
)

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
	t.Parallel()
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
	t.Parallel()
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

// hoursLater is a clock that runs ahead.
func hoursLater(h int) func(*engine.Config) {
	return func(c *engine.Config) {
		c.Now = func() time.Time { return domain.Now().Add(time.Duration(h) * time.Hour) }
	}
}

func TestResumeAtResetHappensOnceAndSurvivesARestart(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	script, _ := mailThenFail(quotaError(time.Now().Add(time.Hour)))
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
	counted := func(ctx context.Context, r *fakeruntime.Runtime, req runtime.PromptRequest) (runtime.TurnResult, error) {
		n.Add(1)
		return fakeruntime.Echo(ctx, r, req)
	}
	s = startSrv(t, dir, counted, nil, nil)
	time.Sleep(100 * time.Millisecond)
	s.stop()
	if n.Load() != 0 {
		t.Fatal("went on before the reset")
	}
	s = startSrv(t, dir, counted, hoursLater(2), nil)
	s.waitFor("resumed", func() bool { return count(s.items(b), domain.KindTurnSummary) == 1 && s.idle(b) })
	if recovery(t, s.last(b, domain.KindError)).State != domain.RecoveryResumed {
		t.Fatal("not marked as resumed")
	}
	if sys := s.last(b, domain.KindSystem); !strings.Contains(*sys.Text, "limit is over") {
		t.Fatalf("no line about it: %s", *sys.Text)
	}
	s.stop()
	s = startSrv(t, dir, counted, hoursLater(2), nil)
	time.Sleep(100 * time.Millisecond)
	s.stop()
	if n.Load() != 1 {
		t.Fatalf("ran %d times", n.Load())
	}
}

func TestAutoResumeSetting(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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

// The claim of a turn that goes on is a small state in the database. The work
// of the user does not get lost when that cannot be written or taken away.
func TestTurnGoesOnAfterRestartWithoutItsClaim(t *testing.T) {
	t.Parallel()
	for name, refuse := range map[string]string{
		"not written":    "BEFORE INSERT ON settings WHEN NEW.key LIKE 'turn_restart:%'",
		"not taken away": "BEFORE DELETE ON settings WHEN OLD.key LIKE 'turn_restart:%'",
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			b := cutOff(t, dir, runtime.ToolCall{ID: "1", Title: "Read notes", Kind: "read", Status: "in_progress"})
			s := startSrv(t, dir, fakeruntime.Echo, nil, func(s *srv) {
				s.inStore("CREATE TRIGGER refuse " + refuse + " BEGIN SELECT RAISE(ABORT, 'disk full'); END")
			})
			defer s.stop()
			s.waitFor("the answer", func() bool { return count(s.items(b), domain.KindTurnSummary) == 1 })
			if p := s.promptTexts(); len(p) != 1 || !strings.Contains(p[0], "do the work") || !strings.Contains(p[0], "Send mail to Bob: completed") {
				t.Fatalf("prompts %q", p)
			}
		})
	}
}

func TestUnclearActionAsksAfterRestart(t *testing.T) {
	t.Parallel()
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

// Not to know what ran is not the same as that nothing ran.
func TestWorkThatCannotBeReadAsksAfterRestart(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cutOff(t, dir, runtime.ToolCall{ID: "1", Title: "Pay the bill", Kind: "mcp", Server: "bank", Tool: "pay", Status: "in_progress"})
	s := startSrv(t, dir, fakeruntime.Echo, nil, func(s *srv) {
		s.inStore("UPDATE items SET created_at = 'unreadable' WHERE kind = 'tool_call'")
	})
	defer s.stop()
	s.waitFor("a card or an answer", func() bool {
		var n int
		s.readStore("SELECT COUNT(*) FROM items WHERE kind IN ('error', 'turn_summary')", &n)
		return n == 1
	})
	if len(s.fake.Runtimes()) != 0 {
		t.Fatalf("went on although nobody knows what ran:\n%s", s.promptTexts()[0])
	}
	var card, hint string
	s.readStore("SELECT id, data FROM items WHERE kind = 'error'", &card, &hint)
	if !strings.Contains(hint, "could not read") {
		t.Fatalf("card %s", hint)
	}
	if _, err := s.eng.RetryTurn(s.ctx, card); err != nil {
		t.Fatal(err)
	}
	s.waitFor("the prompt", func() bool { return len(s.promptTexts()) == 1 })
	if p := s.promptTexts()[0]; strings.Contains(p, "No action had run yet") || !strings.Contains(p, "not known what already ran") {
		t.Fatalf("prompt:\n%s", p)
	}
}

func TestSecondRestartDoesNotLoop(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	b := cutOff(t, dir, runtime.ToolCall{ID: "1", Title: "Read notes", Kind: "read", Status: "completed"})
	s := startSrv(t, dir, func(ctx context.Context, r *fakeruntime.Runtime, req runtime.PromptRequest) (runtime.TurnResult, error) {
		r.Say("again")
		<-ctx.Done()
		return runtime.TurnResult{}, ctx.Err()
	}, nil, nil)
	s.waitFor("second turn", func() bool {
		return s.eng.CurrentTurn(domain.ChatSession(b.ID)) != "" && len(s.fake.Runtimes()) == 1 && len(s.fake.Last().Prompts()) == 1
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
	t.Parallel()
	var fail atomic.Bool
	fail.Store(true)
	s := newSrv(t, func(ctx context.Context, r *fakeruntime.Runtime, req runtime.PromptRequest) (runtime.TurnResult, error) {
		if fail.Load() {
			return runtime.TurnResult{}, errors.New("boom")
		}
		return fakeruntime.Echo(ctx, r, req)
	}, nil)
	a, b := s.bot("ada", domain.BotPermissions{}), s.bot("bea", domain.BotPermissions{})
	g, err := s.groups.Create(s.ctx, domain.GroupInput{Name: domain.Ptr("Team"), MemberIDs: []string{a.ID, b.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.eng.SendGroupMessage(s.ctx, g.ID, engine.MessageInput{Text: "hello"}); err != nil {
		t.Fatal(err)
	}
	inGroup := domain.Bot{ThreadID: g.ThreadID}
	s.waitFor("group error", func() bool { return count(s.items(inGroup), domain.KindError) == 1 })
	rt, err := s.routines.Create(s.ctx, domain.RoutineInput{BotID: b.ID, Name: "News", Prompt: "Read the news",
		Triggers: []domain.Trigger{{Type: domain.TriggerSchedule, Schedule: &domain.Schedule{Type: "interval", EverySeconds: 86400}}}}, "user")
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

// "Try again" in a group on a message from before the member's last answer:
// its turn still shows the message.
func TestRetryOfAnOlderGroupMessageShowsIt(t *testing.T) {
	t.Parallel()
	var failed atomic.Bool
	s := newSrv(t, func(_ context.Context, r *fakeruntime.Runtime, req runtime.PromptRequest) (runtime.TurnResult, error) {
		if strings.Contains(fakeruntime.PromptText(req), "for lunch") && !failed.Swap(true) {
			return runtime.TurnResult{}, errors.New("boom")
		}
		r.Say("ok")
		return runtime.TurnResult{StopReason: runtime.StopEndTurn}, nil
	}, nil)
	g := s.group(s.bot("ada", domain.BotPermissions{}), s.bot("bea", domain.BotPermissions{}))
	inGroup := domain.Bot{ThreadID: g.ThreadID}
	s.sendGroup(g, engine.MessageInput{Text: "@bea hello"})
	s.waitAnswers(g, 1)
	s.sendGroup(g, engine.MessageInput{Text: "@ada what is for lunch?"})
	s.waitFor("the error", func() bool { return count(s.items(inGroup), domain.KindError) == 1 && s.groupIdle(g) })
	s.sendGroup(g, engine.MessageInput{Text: "@ada good morning"})
	s.waitAnswers(g, 2)
	if _, err := s.eng.RetryTurn(s.ctx, s.last(inGroup, domain.KindError).ID); err != nil {
		t.Fatal(err)
	}
	s.waitAnswers(g, 3)
	ps := s.fake.Last().Prompts()
	if p := fakeruntime.PromptText(ps[len(ps)-1]); len(ps) != 2 || !strings.Contains(p, "what is for lunch?") {
		t.Fatalf("prompt %d: %q", len(ps), p)
	}
}

// "Try again" on a routine run that still waits for the bot when the server
// stops: it runs once after the restart and knows what it did before.
func TestRetriedRunThatWaitsSurvivesARestartOnce(t *testing.T) {
	t.Parallel()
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
		Triggers: []domain.Trigger{{Type: domain.TriggerSchedule, Schedule: &domain.Schedule{Type: "interval", EverySeconds: 86400}}}}, "user")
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

// A run beside the chat that a restart cut off has a card with "Continue". Its
// routine says nothing more about it, also when two routines share a name.
func TestLostRunHasOneCard(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s := startSrv(t, dir, fakeruntime.Gate(nil), nil, nil)
	b := s.bot("ada", domain.BotPermissions{})
	for range 2 {
		rt, err := s.routines.Create(s.ctx, domain.RoutineInput{BotID: b.ID, Name: "News", Prompt: "Read the news", Notify: domain.NotifyNever,
			RoutineOptions: domain.RoutineOptions{Beside: true}, Triggers: []domain.Trigger{{Type: domain.TriggerSchedule, Schedule: &domain.Schedule{Type: "interval", EverySeconds: 86400}}}}, "user")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.routines.RunNow(s.ctx, rt.ID); err != nil {
			t.Fatal(err)
		}
	}
	s.waitFor("both runs", func() bool { return len(s.promptTexts()) == 2 })
	s.stop()
	s = startSrv(t, dir, fakeruntime.Echo, nil, nil)
	defer s.stop()
	ctx, end := context.WithCancel(s.ctx)
	var loop sync.WaitGroup
	loop.Go(func() { s.routines.Run(ctx, time.Now()) })
	defer loop.Wait()
	defer end()
	s.waitFor("the runs are over", func() bool {
		runs, err := s.store.RunningRoutineRuns(s.ctx)
		return err == nil && len(runs) == 0
	})
	if n := count(s.items(b), domain.KindError); n != 2 {
		t.Errorf("%d cards", n)
	}
	if n := count(s.items(b), domain.KindSystem); n != 0 {
		t.Errorf("%d more notes: %q", n, domain.Deref(s.last(b, domain.KindSystem).Text))
	}
}
