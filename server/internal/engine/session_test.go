package engine_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/engine/fakeruntime"
	"acorn/internal/runtime"
	"acorn/internal/threads"
)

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
	t.Parallel()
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

func TestFreshSessionThatFailsKeepsTheOldOne(t *testing.T) {
	t.Parallel()
	for name, refuse := range map[string]string{
		"the note": "BEFORE INSERT ON items WHEN NEW.kind = 'system'",
		"the mark": "BEFORE INSERT ON settings WHEN NEW.key LIKE 'fresh_session:%'",
	} {
		t.Run(name, func(t *testing.T) {
			s := newSrv(t, nil, nil)
			b := s.bot("ada", domain.BotPermissions{})
			s.talk(b, "the secret word is banana")
			old := s.fake.Last()
			s.inStore("CREATE TRIGGER refuse " + refuse + " BEGIN SELECT RAISE(ABORT, 'disk full'); END")
			if _, err := s.eng.FreshSession(s.ctx, b.ID); err == nil || !strings.Contains(err.Error(), "disk full") {
				t.Errorf("the user hears %v", err)
			}
			s.inStore("DROP TRIGGER refuse")
			for _, it := range s.items(b) {
				if it.Kind == domain.KindSystem && it.Status != domain.ItemCancelled {
					t.Errorf("the chat says %q", domain.Deref(it.Text))
				}
			}
			s.talk(b, "still there?")
			if old.Closed() || s.fake.Last() != old {
				t.Error("the old session is gone")
			}
		})
	}
}

func TestCompactWithoutOwnWay(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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

func TestBotFromTheTrashDoesNotGetWhatWasBeforeItsFreshSession(t *testing.T) {
	t.Parallel()
	s := newSrv(t, nil, nil)
	b := s.bot("ada", domain.BotPermissions{})
	s.talk(b, "the secret word is banana")
	if _, err := s.eng.FreshSession(s.ctx, b.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.store.DeleteBot(s.ctx, b.ID, domain.Now(), domain.BotTrash{}); err != nil {
		t.Fatal(err)
	}
	s.eng.BotRemoved(s.ctx, b.ID)
	if err := s.store.RestoreBot(s.ctx, b.ID, b.Handle, domain.Now()); err != nil {
		t.Fatal(err)
	}
	s.talk(b, "hello again")
	p := s.lastPrompt()
	if all := recentText(p.Handoff) + fakeruntime.PromptText(p); strings.Contains(all, "banana") {
		t.Fatalf("the restored bot got:\n%s", all)
	}
}

func TestHandoffDoesNotTellTheWordsOfACallAsAcorns(t *testing.T) {
	t.Parallel()
	e := newEnv(t, nil)
	b := e.bot("ada", domain.BotPermissions{})
	it := domain.Item{ThreadID: b.ThreadID, Kind: domain.KindMeeting, Author: threads.BotAuthor(b), Status: domain.ItemDone, Text: domain.Ptr("text of others"),
		Data: domain.MustJSON(domain.MeetingCardData{MeetingID: "m1", Title: "title of others", Notes: "notes of others", Summary: "summary of others"})}
	if err := e.store.CreateItem(e.ctx, &it); err != nil {
		t.Fatal(err)
	}
	if got := e.eng.TranscriptSummary(e.ctx, b); !strings.Contains(got, "id m1") || strings.Contains(got, "of others") {
		t.Fatalf("handoff:\n%s", got)
	}
}
