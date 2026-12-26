package engine_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/engine/fakeruntime"
	"acorn/internal/runtime"
	"acorn/internal/store"
)

func TestSideQuestion(t *testing.T) {
	t.Parallel()
	release := make(chan struct{})
	s := newSrv(t, func(ctx context.Context, r *fakeruntime.Runtime, req runtime.PromptRequest) (runtime.TurnResult, error) {
		if strings.Contains(fakeruntime.PromptText(req), "long job") {
			r.Host().Emit(runtime.ToolCall{ID: "1", Title: "Count the files", Kind: "execute", Status: "in_progress"})
			select {
			case <-release:
			case <-ctx.Done():
			}
		}
		return fakeruntime.Echo(ctx, r, req)
	}, nil)
	b := s.bot("ada", domain.BotPermissions{})
	s.say(b, "long job")
	s.waitFor("job", func() bool { return count(s.items(b), domain.KindToolCall) == 1 })
	side, _, err := s.eng.AskSide(s.ctx, b.ID, engine.MessageInput{Text: "how far are you?"})
	if err != nil {
		t.Fatal(err)
	}
	inSide := domain.Bot{ThreadID: side.ThreadID}
	s.waitFor("side answer", func() bool { return count(s.items(inSide), domain.KindTurnSummary) == 1 })
	if st := s.eng.StatusOf(b); st.CurrentTurnID == nil || st.QueueLength != 0 {
		t.Fatalf("the chat was disturbed: %+v", st)
	}
	rt := s.fake.Last()
	h := recentText(rt.Prompts()[0].Handoff)
	if !strings.Contains(h, "long job") || !strings.Contains(h, "Count the files") {
		t.Fatalf("the side chat does not know the chat:\n%s", h)
	}
	if got := fakeruntime.SessionOf(rt.Config()); got.SideID() != side.ID {
		t.Fatalf("session %s", got)
	}
	if count(s.items(b), domain.KindUserMessage) != 1 {
		t.Fatal("the question is in the chat")
	}
	// A second question quotes the answer, and is sent twice by an app that
	// got no answer the first time.
	said := s.last(inSide, domain.KindAssistantMessage)
	ask := engine.MessageInput{Text: "and now?", ClientID: "c-1", Quotes: []engine.QuoteInput{{ItemID: said.ID, Quote: "how far", Comment: "still true?"}}}
	again, first2, err := s.eng.AskSide(s.ctx, b.ID, ask)
	if err != nil || again.ID != side.ID {
		t.Fatalf("%v %v", again.ID, err)
	}
	if _, twice, err := s.eng.AskSide(s.ctx, b.ID, ask); err != nil || twice.ID != first2.ID {
		t.Fatalf("sent twice: %v %v", twice.ID, err)
	}
	s.waitFor("second side answer", func() bool {
		sd, _ := s.eng.Side(s.ctx, b.ID)
		return count(s.items(inSide), domain.KindTurnSummary) == 2 && sd.Status.State == domain.StateIdle
	})
	if p := rt.Prompts()[1].Content[0].Text; !strings.Contains(p, "> how far") || !strings.Contains(p, "Comment: still true?") {
		t.Fatalf("the quote did not reach the brain:\n%s", p)
	}
	close(release)
	s.waitFor("job done", func() bool { return count(s.items(b), domain.KindTurnSummary) == 1 && s.idle(b) })
	first, err := s.eng.MoveSide(s.ctx, side.ID)
	if err != nil || *first.Text != "how far are you?" {
		t.Fatalf("%v %+v", err, first)
	}
	if count(s.items(b), domain.KindUserMessage) != 3 {
		t.Fatalf("%v", kinds(s.items(b)))
	}
	if _, err := s.eng.Side(s.ctx, b.ID); err == nil {
		t.Fatal("the side chat is still open")
	}
	s.talk(b, "thanks")
	if a := *s.last(b, domain.KindAssistantMessage).Text; !strings.Contains(a, "moved a side talk") || !strings.Contains(a, "how far are you?") {
		t.Fatalf("the chat does not know it: %s", a)
	}
}

// askedAside opens a side chat with one question and its answer.
func (e *env) askedAside(b domain.Bot, text string) domain.SideChat {
	e.t.Helper()
	side, _, err := e.eng.AskSide(e.ctx, b.ID, engine.MessageInput{Text: text})
	if err != nil {
		e.t.Fatal(err)
	}
	e.waitFor("the answer in the side chat", func() bool {
		sd, err := e.eng.Side(e.ctx, b.ID)
		return err == nil && sd.Status.State == domain.StateIdle && count(e.items(domain.Bot{ThreadID: side.ThreadID}), domain.KindTurnSummary) == 1
	})
	return side
}

// A question can come from another device while the side chat moves into the
// chat. The app hears that it was not taken, or it is somewhere.
func TestMessageDuringAMoveIsNotLost(t *testing.T) {
	t.Parallel()
	e := newEnv(t, nil)
	for i := range 30 {
		b := e.bot(fmt.Sprintf("ada%d", i), domain.BotPermissions{})
		side := e.askedAside(b, "one")
		sent := make(chan error)
		go func() {
			_, err := e.eng.MessageSide(e.ctx, side.ID, engine.MessageInput{Text: "two"})
			sent <- err
		}()
		_, moveErr := e.eng.MoveSide(e.ctx, side.ID)
		sendErr := <-sent
		if moveErr != nil && !errors.Is(moveErr, engine.ErrSideBusy) {
			t.Fatal(moveErr)
		}
		if sendErr != nil {
			if !errors.Is(sendErr, store.ErrNotFound) {
				t.Fatal(sendErr)
			}
			continue
		}
		in := b
		if moveErr != nil {
			in = domain.Bot{ThreadID: side.ThreadID}
		}
		var said []string
		for _, it := range e.items(in) {
			if it.Kind == domain.KindUserMessage {
				said = append(said, domain.Deref(it.Text))
			}
		}
		if strings.Join(said, ",") != "one,two" {
			t.Fatalf("round %d: the message was taken, and what is left is %q (move: %v)", i, said, moveErr)
		}
	}
}

// A move that broke off half way can be tried again.
func TestMoveSideAgainDoesNotCopyTwice(t *testing.T) {
	t.Parallel()
	e := newEnv(t, nil)
	b := e.bot("ada", domain.BotPermissions{})
	side := e.askedAside(b, "one")
	e.inStore("CREATE TRIGGER refuse BEFORE INSERT ON items WHEN NEW.kind = 'assistant_message' AND NEW.thread_id = '" + b.ThreadID + "' BEGIN SELECT RAISE(ABORT, 'disk full'); END")
	if _, err := e.eng.MoveSide(e.ctx, side.ID); err == nil {
		t.Fatal("the move worked without the answer")
	}
	e.inStore("DROP TRIGGER refuse")
	first, err := e.eng.MoveSide(e.ctx, side.ID)
	if err != nil || domain.Deref(first.Text) != "one" {
		t.Fatalf("%+v %v", first, err)
	}
	if items := e.items(b); count(items, domain.KindUserMessage) != 1 || count(items, domain.KindAssistantMessage) != 1 {
		t.Fatalf("the chat holds %v", kinds(items))
	}
}
