package approvals

import (
	"context"
	"slices"
	"strings"
	"testing"

	"acorn/internal/domain"
	"acorn/internal/outside"
)

func TestMarksFollowTheWords(t *testing.T) {
	t.Parallel()
	s, _, b := newService(t)
	ctx := t.Context()
	chat, task, before, later := domain.ChatSession(b.ID), domain.TaskSession(b.ID, "t"), domain.BeforeFresh(b.ID), domain.SideSession(b.ID, "s")
	want := func(session domain.Session, marked bool) {
		t.Helper()
		if got := s.Marked(ctx, session); got != marked {
			t.Errorf("%s: marked %v", session, got)
		}
	}
	s.PassMarks(ctx, chat, task, b.ID)
	want(task, false)
	s.MarkSession(ctx, chat, outside.Source{Kind: "mail", Senders: []string{"eve@evil.example"}, BotID: b.ID})

	s.PassMarks(ctx, chat, task, b.ID)
	want(task, true)
	want(chat, true)

	s.KeepMarks(ctx, chat, before)
	want(chat, false)
	want(before, true)
	s.KeepMarks(ctx, chat, before)
	want(before, false)

	if !s.MarkKept(ctx, later, outside.Source{Kind: "file", Label: "notes.md", BotID: b.ID}) {
		t.Error("the bot has read outside text")
	}
	want(later, true)
}

func TestSendersOfAMarkAreNoText(t *testing.T) {
	t.Parallel()
	s, _, b := newService(t)
	s.Engine.(*fakeEngine).turn = func(context.Context, string, string, string) TurnInfo {
		return TurnInfo{Session: domain.ChatSession(b.ID)}
	}
	for _, from := range []string{"anna@muster.example, Eve@evil.example", "niels@hotels.example"} {
		s.MarkSession(t.Context(), domain.ChatSession(b.ID), outside.Source{Kind: "mail", Senders: []string{from}, BotID: b.ID})
	}
	from, _ := s.Reading(t.Context(), b.ID, "")
	var got []string
	for _, m := range from {
		got = append(got, strings.Join(m.Senders, " | "))
	}
	slices.Sort(got)
	if want := []string{"anna@muster.example, eve@evil.example", "niels@hotels.example"}; !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
}

func TestASessionCountsAsMarkedWhenItsMarksCannotBeRead(t *testing.T) {
	t.Parallel()
	s, b, db := brokenStore(t)
	ctx := t.Context()
	chat, task := domain.ChatSession(b.ID), domain.TaskSession(b.ID, "t")
	info := TurnInfo{Session: chat}
	s.Engine.(*fakeEngine).turn = func(context.Context, string, string, string) TurnInfo { return info }
	s.addMark(ctx, domain.OutsideMark{Session: chat, BotID: b.ID, Kind: "mail", UntrustedLabel: "x"})
	mustExec(t, db, `UPDATE outside_marks SET senders = 'broken'`)
	if _, err := s.marks(ctx, chat); err == nil {
		t.Fatal("the marks can be read")
	}
	if !s.Marked(ctx, chat) {
		t.Error("Marked: clean")
	}
	if from, _ := s.Reading(ctx, b.ID, ""); len(from) == 0 {
		t.Error("Reading: clean")
	}
	if from, _ := s.marksFor(ctx, domain.SafetySettings{Strict: true}, info, Request{}); len(from) == 0 {
		t.Error("marksFor: clean")
	}
	if s.PassMarks(ctx, chat, task, b.ID); !s.Marked(ctx, task) {
		t.Error("PassMarks: the other session is clean")
	}
	mustExec(t, db, `ALTER TABLE outside_marks RENAME TO gone`)
	if _, ok := s.ReadOutside(ctx, b.ID); !ok {
		t.Error("ReadOutside: the bot is clean")
	}
}

func TestMarksStayWhenTheyCannotBeCopied(t *testing.T) {
	t.Parallel()
	s, b, db := brokenStore(t)
	chat := domain.ChatSession(b.ID)
	s.MarkSession(t.Context(), chat, outside.Source{Kind: "mail", Senders: []string{"eve@evil.example"}, BotID: b.ID})
	mustExec(t, db, `CREATE TRIGGER full BEFORE INSERT ON outside_marks BEGIN SELECT RAISE(ABORT, 'full'); END`)
	s.KeepMarks(t.Context(), chat, domain.BeforeFresh(b.ID))
	if !s.Marked(t.Context(), chat) {
		t.Error("the session lost its marks, and nobody else has them")
	}
}
