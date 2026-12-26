package engine_test

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/engine/fakeruntime"
	"acorn/internal/outside"
	"acorn/internal/runtime"
	"acorn/internal/threads"
)

// longWork holds every turn whose message says "long" until release is
// closed (or it is stopped); any other gets an answer at once.
func longWork(release chan struct{}) fakeruntime.Script {
	return func(ctx context.Context, r *fakeruntime.Runtime, req runtime.PromptRequest) (runtime.TurnResult, error) {
		text := fakeruntime.PromptText(req)
		last := text[strings.LastIndex(text, "]\n\n")+1:]
		if strings.Contains(last, "long") {
			r.Host().Emit(runtime.TextDelta{Channel: "message", Text: "I start with it."})
			for {
				select {
				case <-release:
					r.Host().Emit(runtime.TextDelta{Channel: "message", Text: " The work is done."})
					return runtime.TurnResult{StopReason: runtime.StopEndTurn}, nil
				case <-r.SteerCh():
				case <-r.CancelCh():
					return runtime.TurnResult{StopReason: runtime.StopCancelled}, nil
				case <-ctx.Done():
					return runtime.TurnResult{}, ctx.Err()
				}
			}
		}
		r.Host().Emit(runtime.TextDelta{Channel: "message", Text: "Quick answer."})
		return runtime.TurnResult{StopReason: runtime.StopEndTurn}, nil
	}
}

func frontOf(r *fakeruntime.Runtime) bool {
	return fakeruntime.SessionOf(r.Config()).Kind == domain.SessionFront
}

// prompts of the chat's own session, and of its front sessions.
func (e *env) promptsBySession() (own, front []string) {
	for _, r := range e.fake.Runtimes() {
		for _, p := range r.Prompts() {
			if frontOf(r) {
				front = append(front, fakeruntime.PromptText(p))
			} else {
				own = append(own, fakeruntime.PromptText(p))
			}
		}
	}
	return own, front
}

func (e *env) answers(b domain.Bot) []string {
	var out []string
	for _, it := range e.items(b) {
		if it.Kind == domain.KindAssistantMessage && it.Status == domain.ItemDone {
			out = append(out, domain.Deref(it.Text))
		}
	}
	return out
}

// freeEnv is for a bubble (synctest): a turn takes no time there while anything
// works, so it gets long only when a test lets time pass.
func freeEnv(t *testing.T, after time.Duration) (*env, chan struct{}) {
	release := make(chan struct{})
	return newEnvCfg(t, longWork(release), nil, engine.Config{FreeAfter: after}), release
}

func (e *env) busy(b domain.Bot) {
	e.t.Helper()
	e.say(b, "something long please")
	e.waitFor("the work runs", func() bool { own, _ := e.promptsBySession(); return len(own) == 1 })
}

func TestChatStaysFreeDuringLongWork(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		e, release := freeEnv(t, 100*time.Millisecond)
		b := e.bot("ada", domain.BotPermissions{})
		e.busy(b)
		work := *e.status(b).CurrentTurnID

		// It waits first: the work could end soon.
		msg := e.say(b, "how far are you?")
		if st := e.status(b); !slices.Contains(st.Queue, msg.ID) {
			t.Fatalf("the message does not wait: %+v", st)
		}
		e.waitFor("the answer", func() bool { return slices.Contains(e.answers(b), "Quick answer.") })
		e.waitFor("the front is done", func() bool { return len(e.status(b).Answers) == 0 })
		st := e.status(b)
		if st.CurrentTurnID == nil || *st.CurrentTurnID != work || st.QueueLength != 0 {
			t.Fatalf("the work does not go on alone: %+v", st)
		}
		_, front := e.promptsBySession()
		if !st.Free {
			t.Fatal("the status does not say that the chat is free")
		}
		if len(front) != 1 || !strings.Contains(front[0], "something long please") || !strings.Contains(front[0], "how far are you?") {
			t.Fatalf("front prompts: %q", front)
		}

		// The second message meets the same session; it hears only what is new.
		e.say(b, "and the weather?")
		e.waitFor("the second answer", func() bool { _, f := e.promptsBySession(); return len(f) == 2 && len(e.status(b).Answers) == 0 })
		if _, front = e.promptsBySession(); strings.Contains(front[1], "how far are you?") {
			t.Fatalf("it is told what it said itself: %q", front[1])
		}

		close(release)
		e.waitFor("idle", func() bool { return e.idle(b) })
		if a := e.answers(b); !slices.Contains(a, "I start with it. The work is done.") {
			t.Fatalf("answers %q", a)
		}
		// The next message goes to the chat's own session, which learns of it once.
		e.say(b, "thanks")
		e.waitFor("the third", func() bool { own, _ := e.promptsBySession(); return len(own) == 2 && e.idle(b) })
		e.say(b, "bye")
		e.waitFor("the fourth", func() bool { own, _ := e.promptsBySession(); return len(own) == 3 && e.idle(b) })
		own, _ := e.promptsBySession()
		for _, w := range []string{"how far are you?", "and the weather?", "Quick answer."} {
			if !strings.Contains(own[1], w) || strings.Contains(own[2], w) {
				t.Errorf("%q: told in %q, then %q", w, own[1], own[2])
			}
		}
		if strings.Contains(own[1], "something long") {
			t.Errorf("it is told what it did itself: %q", own[1])
		}
	})
}

func TestMoreThanOneLongTurn(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		e, release := freeEnv(t, 30*time.Millisecond)
		b := e.bot("ada", domain.BotPermissions{})
		e.busy(b)
		e.say(b, "also long")
		e.waitFor("two at work", func() bool { return len(e.status(b).Answers) == 1 })
		e.say(b, "hello?")
		e.waitFor("an answer", func() bool { return slices.Contains(e.answers(b), "Quick answer.") })
		// Stop ends all that runs in the chat.
		if !e.eng.Cancel(e.ctx, b.ID) {
			t.Fatal("nothing stopped")
		}
		e.waitFor("idle", func() bool { return e.idle(b) })
		close(release)
	})
}

func TestOneFrontKeepsTheOrder(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		e, release := freeEnv(t, 100*time.Millisecond)
		defer close(release)
		b := e.bot("ada", domain.BotPermissions{})
		e.busy(b)
		for _, s := range []string{"one", "two", "three", "four"} {
			e.say(b, s)
		}
		e.waitFor("four answers", func() bool { _, f := e.promptsBySession(); return len(f) == 4 })
		_, front := e.promptsBySession()
		for i, s := range []string{"one", "two", "three", "four"} {
			if !strings.HasSuffix(strings.TrimSpace(front[i]), s) {
				t.Fatalf("message %d: %q", i, front[i])
			}
		}
	})
}

func TestHeldMessageStaysWithTheWork(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		e, release := freeEnv(t, 30*time.Millisecond)
		defer close(release)
		b := e.bot("ada", domain.BotPermissions{})
		e.busy(b)
		time.Sleep(60 * time.Millisecond)
		it, err := e.eng.SendUserMessage(e.ctx, b.ID, engine.MessageInput{Text: "for the work", Hold: true})
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(150 * time.Millisecond)
		if st := e.status(b); !slices.Contains(st.Queue, it.ID) || len(e.fake.Runtimes()) != 1 {
			t.Fatalf("it left: %+v", st)
		}
		e.eng.ReleaseMessage(b.ID, it.ID)
		e.waitFor("an answer", func() bool { return slices.Contains(e.answers(b), "Quick answer.") })
	})
}

// The front session sees the work, steers it and stops it.
func TestFrontSteersTheWork(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		for _, steerable := range []bool{true, false} {
			e, release := freeEnv(t, 30*time.Millisecond)
			e.fake.Steerable = steerable
			b := e.bot("ada", domain.BotPermissions{})
			e.busy(b)
			e.say(b, "how far?")
			e.waitFor("an answer", func() bool { return slices.Contains(e.answers(b), "Quick answer.") && len(e.status(b).Answers) == 0 })
			front := domain.FrontSession(b.ID, 1)
			if ws := e.eng.ChatWorks(e.ctx, domain.ChatSession(b.ID)); len(ws) != 0 {
				t.Fatalf("the chat's own session sees %+v", ws)
			}
			ws := e.eng.ChatWorks(e.ctx, front)
			if len(ws) != 1 || ws[0].Title != "something long please" || !slices.Contains(ws[0].LastSteps, "said: I start with it.") {
				t.Fatalf("works %+v", ws)
			}
			now, err := e.eng.MessageWork(e.ctx, front, "", "leave out Berlin")
			if err != nil || now != steerable {
				t.Fatalf("steerable %v: now %v, %v", steerable, now, err)
			}
			if err := e.eng.StopWorkOf(front, "chat"); err != nil {
				t.Fatal(err)
			}
			turns := 1
			if !steerable {
				turns = 2 // the message is the next turn
			}
			e.waitFor("idle", func() bool { own, _ := e.promptsBySession(); return len(own) == turns && e.idle(b) })
			own, _ := e.promptsBySession()
			if steerable {
				if s := e.fake.Runtimes()[0].Steered(); len(s) != 1 || !strings.Contains(s[0][0].Text, "leave out Berlin") {
					t.Fatalf("steered %+v", s)
				}
			} else if len(own) != 2 || !strings.Contains(own[1], "leave out Berlin") {
				t.Fatalf("it does not go on with the message: %q", own)
			}
			if _, err := e.eng.MessageWork(e.ctx, front, "", "too late"); err == nil {
				t.Fatal("a message to work that has ended")
			}
			close(release)
		}
	})
}

// What one session read marks the other one: their words go back and forth.
func TestFrontPassesTheMarks(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		e, release := freeEnv(t, 30*time.Millisecond)
		defer close(release)
		b := e.bot("ada", domain.BotPermissions{})
		e.busy(b)
		e.appr.MarkSession(e.ctx, domain.ChatSession(b.ID), outside.Source{Kind: "web", Label: "one.example", BotID: b.ID})
		front := domain.FrontSession(b.ID, 1)
		labels := func(s domain.Session) (out []string) {
			ms, _ := e.store.OutsideMarks(e.ctx, s, time.Time{})
			for _, m := range ms {
				out = append(out, m.Label)
			}
			return out
		}
		e.say(b, "how far?")
		e.waitFor("an answer", func() bool { return slices.Contains(e.answers(b), "Quick answer.") && len(e.status(b).Answers) == 0 })
		if !slices.Contains(labels(front), "one.example") {
			t.Fatalf("the front session is not marked: %v", labels(front))
		}
		e.appr.MarkSession(e.ctx, front, outside.Source{Kind: "web", Label: "two.example", BotID: b.ID})
		e.say(b, "and now?")
		e.waitFor("the mark comes back", func() bool { return slices.Contains(labels(domain.ChatSession(b.ID)), "two.example") })
	})
}

// A request for approval of the front session shows on the chat.
func TestFrontApproval(t *testing.T) {
	t.Parallel()
	release := make(chan struct{})
	defer close(release)
	long := longWork(release)
	ask := fakeruntime.ToolWithPermission(runtime.ToolCall{ID: "x", Title: "Run rm", Kind: "execute"})
	e := newEnvCfg(t, func(ctx context.Context, r *fakeruntime.Runtime, req runtime.PromptRequest) (runtime.TurnResult, error) {
		if frontOf(r) {
			return ask(ctx, r, req)
		}
		return long(ctx, r, req)
	}, nil, engine.Config{FreeAfter: 30 * time.Millisecond})
	b := e.bot("ada", domain.BotPermissions{Shell: true})
	b.ApprovalPreset = domain.PresetCareful
	if err := e.store.UpdateBot(e.ctx, b.ID, func(x *domain.Bot) error { *x = b; return nil }); err != nil {
		t.Fatal(err)
	}
	e.busy(b)
	e.say(b, "remove it")
	e.waitFor("the request", func() bool {
		st := e.status(b)
		return st.State == domain.StateWaitingApproval && len(st.Answers) == 1 && st.Answers[0].State == domain.StateWaitingApproval
	})
	// The user can go on talking meanwhile: the next session answers.
	e.say(b, "wait, what is it?")
	e.waitFor("another session", func() bool { return len(e.status(b).Answers) == 2 })
}

// After a restart the work and the answer beside it go on apart, each once.
// None of them takes up what the other was asked, also when that waits for
// "Continue" because one of its actions may have taken effect.
func TestRestartKeepsTheSessionsApart(t *testing.T) {
	for _, unclear := range []int{-1, 0, 1} { // the turn with a running action
		t.Run([]string{"both go on", "the work waits", "the question waits"}[unclear+1], func(t *testing.T) {
			restartApart(t, unclear)
		})
	}
}

func restartApart(t *testing.T, unclear int) {
	var b domain.Bot
	texts := []string{"the work", "the question"}
	e := startSrv(t, t.TempDir(), nil, nil, func(s *srv) {
		b = s.bot("hal", domain.BotPermissions{})
		create := func(it domain.Item) string {
			t.Helper()
			if err := s.store.CreateItem(s.ctx, &it); err != nil {
				t.Fatal(err)
			}
			return it.ID
		}
		var turns []string
		for i, text := range texts {
			turn := domain.NewID()
			id := create(domain.Item{ThreadID: b.ThreadID, Kind: domain.KindUserMessage, Author: threads.UserAuthor(), Status: domain.ItemDone, TurnID: &turn,
				Text: &text, Data: json.RawMessage(`{"attachments":[],"voice":false}`)})
			if err := s.store.CreateTurn(s.ctx, domain.Turn{ID: turn, ThreadID: b.ThreadID, BotID: b.ID, Trigger: "user", Status: "running", Brain: b.Brain,
				InputItemID: id, StartedAt: domain.Now().Add(time.Duration(i) * time.Second)}); err != nil {
				t.Fatal(err)
			}
			if i == unclear {
				create(domain.Item{ThreadID: b.ThreadID, Kind: domain.KindToolCall, Author: threads.BotAuthor(b), Status: domain.ItemStreaming, TurnID: &turn,
					Text: domain.Ptr("send the mail"), Data: domain.MustJSON(domain.ToolCallData{Title: "send the mail", Kind: "execute", Status: "in_progress"})})
			}
			turns = append(turns, turn)
		}
		if err := s.store.SetSetting(s.ctx, "front_told:"+b.ID, `["`+turns[1]+`"]`); err != nil {
			t.Fatal(err)
		}
	})
	t.Cleanup(e.stop)
	prompts := func(n int) []string {
		e.waitFor("the prompts", func() bool {
			own, front := e.promptsBySession()
			return len(own)+len(front) == n && e.idle(b) && len(e.status(b).Answers) == 0
		})
		own, front := e.promptsBySession()
		return append(own, front...)
	}
	check := func(p, does, leaves string) {
		t.Helper()
		apart, _, ok := strings.Cut(p[strings.LastIndex(p, "Do no part of them here")+1:], "]")
		if !strings.HasSuffix(p, does) || !ok || !strings.Contains(p, "Do no part of them here") ||
			!strings.Contains(apart, `"`+leaves+`"`) || strings.Contains(apart, `"`+does+`"`) || strings.Contains(p, "you also talked with the user") {
			t.Fatalf("for %q: %q", does, p)
		}
	}
	if unclear < 0 {
		p := prompts(2)
		check(p[0], texts[0], texts[1])
		check(p[1], texts[1], texts[0])
		return
	}
	check(prompts(1)[0], texts[1-unclear], texts[unclear])
	var card string
	for _, it := range e.items(b) {
		if it.Kind == domain.KindError {
			card = it.ID
		}
	}
	if _, err := e.eng.RetryTurn(e.ctx, card); err != nil {
		t.Fatal(err)
	}
	all := prompts(2)
	last := all[0]
	if !strings.HasSuffix(last, texts[unclear]) {
		last = all[1]
	}
	if !strings.HasSuffix(last, texts[unclear]) || !strings.Contains(last, "it is not known whether they took effect") || strings.Contains(last, "Do no part of them") {
		t.Fatalf("after Continue: %q", last)
	}
}
