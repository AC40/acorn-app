package engine_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/engine/fakeruntime"
	"acorn/internal/runtime"
)

func decodeData[T any](t *testing.T, it domain.Item) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(it.Data, &v); err != nil {
		t.Fatalf("%s: %v", it.Data, err)
	}
	return v
}

func (e *env) talk(b domain.Bot, texts ...string) {
	e.t.Helper()
	n := count(e.items(b), domain.KindTurnSummary)
	for i, x := range texts {
		e.say(b, x)
		e.waitFor("turn", func() bool { return count(e.items(b), domain.KindTurnSummary) == n+i+1 && e.idle(b) })
	}
}

func (e *env) lastPrompt() runtime.PromptRequest {
	ps := e.fake.Last().Prompts()
	return ps[len(ps)-1]
}

func recentText(h *runtime.Handoff) string {
	if h == nil {
		return ""
	}
	var b strings.Builder
	b.WriteString(h.Summary + "\n")
	for _, t := range h.Recent {
		b.WriteString(t.Author + ": " + t.Text + "\n")
	}
	return b.String()
}

func TestFreshSession(t *testing.T) {
	s := newSrv(t, nil, nil)
	b := s.bot("ada", domain.BotPermissions{})
	if _, err := s.eng.FreshSession(s.ctx, b.ID); !errors.Is(err, engine.ErrAlreadyFresh) {
		t.Fatalf("empty chat: %v", err)
	}
	s.talk(b, "the secret word is banana")
	old := s.fake.Last()
	if _, err := s.eng.FreshSession(s.ctx, b.ID); err != nil {
		t.Fatal(err)
	}
	if !old.Closed() {
		t.Fatal("the old session is still open")
	}
	div := s.last(b, domain.KindSystem)
	if d := decodeData[domain.SystemData](t, div); domain.Deref(d.Code) != "fresh_session" {
		t.Fatalf("%+v", d)
	}
	// Back, as long as nothing was said.
	if err := s.eng.UndoFresh(s.ctx, b.ID); err != nil {
		t.Fatal(err)
	}
	s.talk(b, "still there?")
	if id := s.fake.Last().Config().ResumeID; id == "" {
		t.Fatal("the undone session was not resumed")
	}
	if _, err := s.eng.FreshSession(s.ctx, b.ID); err != nil {
		t.Fatal(err)
	}
	s.talk(b, "hello again")
	if id := s.fake.Last().Config().ResumeID; id != "" {
		t.Fatalf("resumed %s", id)
	}
	p := s.lastPrompt()
	if all := recentText(p.Handoff) + fakeruntime.PromptText(p); strings.Contains(all, "banana") || !strings.Contains(all, "fresh session") {
		t.Fatalf("the new session got:\n%s", all)
	}
	if err := s.eng.UndoFresh(s.ctx, b.ID); !errors.Is(err, engine.ErrCannotUndo) {
		t.Fatalf("undo after a message: %v", err)
	}
}

func TestCompactWithoutOwnWay(t *testing.T) {
	s := newSrv(t, nil, nil)
	b := s.bot("ada", domain.BotPermissions{})
	if _, err := s.eng.Compact(s.ctx, b.ID); !errors.Is(err, engine.ErrNothingToCompact) {
		t.Fatalf("empty chat: %v", err)
	}
	s.talk(b, "one", "two")
	if _, err := s.eng.Compact(s.ctx, b.ID); err != nil {
		t.Fatal(err)
	}
	s.waitFor("compaction", func() bool {
		return count(s.items(b), domain.KindCompaction) == 1 && s.last(b, domain.KindCompaction).Status == domain.ItemDone
	})
	it := s.last(b, domain.KindCompaction)
	if d := decodeData[domain.CompactionData](t, it); d.Reason != "manual" || *it.Text != "SUMMARY FROM OLD BRAIN" {
		t.Fatalf("%+v %q", d, *it.Text)
	}
	s.talk(b, "three")
	if h := s.lastPrompt().Handoff; h == nil || h.Summary != "SUMMARY FROM OLD BRAIN" {
		t.Fatalf("handoff %+v", h)
	}
}

func TestContextMeter(t *testing.T) {
	size := 1000
	s := newSrv(t, func(ctx context.Context, r *fakeruntime.Runtime, req runtime.PromptRequest) (runtime.TurnResult, error) {
		r.Host().Emit(runtime.Context{Tokens: size, Window: 10000})
		size *= 3
		r.Host().Emit(runtime.Context{Tokens: size, Window: 10000})
		return fakeruntime.Echo(ctx, r, req)
	}, nil)
	b := s.bot("ada", domain.BotPermissions{})
	if s.eng.ContextOf(s.ctx, b.ID) != nil {
		t.Fatal("a new bot has a size")
	}
	s.talk(b, "one")
	if c := s.eng.ContextOf(s.ctx, b.ID); c == nil || c.UsedTokens != 3000 || c.WindowTokens != 10000 {
		t.Fatalf("%+v", c)
	}
	// Another model of the same agent: the size stays, its window is not known.
	nb := b.Brain
	nb.Model = "m2"
	if _, err := s.eng.SwitchBrain(s.ctx, b.ID, nb); err != nil {
		t.Fatal(err)
	}
	s.waitFor("window", func() bool {
		c := s.eng.ContextOf(s.ctx, b.ID)
		return c != nil && c.WindowTokens == 0 && c.UsedTokens == 3000
	})
	if _, err := s.eng.FreshSession(s.ctx, b.ID); err != nil {
		t.Fatal(err)
	}
	if c := s.eng.ContextOf(s.ctx, b.ID); c != nil {
		t.Fatalf("a fresh session has a size: %+v", c)
	}
}

func TestPreviewSwitch(t *testing.T) {
	s := newSrv(t, nil, nil)
	b := s.bot("ada", domain.BotPermissions{})
	if p, _ := s.eng.PreviewSwitch(s.ctx, b.ID, otherBrain); p.LosesContext {
		t.Fatal("an empty chat loses nothing")
	}
	s.talk(b, "one", "two")
	same := b.Brain
	same.Model = "m2"
	if p, _ := s.eng.PreviewSwitch(s.ctx, b.ID, same); p.LosesContext {
		t.Fatal("the same agent keeps the session")
	}
	p, err := s.eng.PreviewSwitch(s.ctx, b.ID, otherBrain)
	if err != nil || !p.LosesContext || p.Messages != 4 || p.Carried != 4 || !p.LiveSummary {
		t.Fatalf("%+v %v", p, err)
	}
}

func TestSideQuestion(t *testing.T) {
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
	if got := rt.Config().MCPServers[0].Headers["X-Acorn-Side"]; got != side.ID {
		t.Fatalf("header %q", got)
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
