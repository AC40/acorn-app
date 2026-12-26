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

	// Another session that reads its words has read the mail too.
	s.PassMarks(ctx, chat, task, b.ID)
	want(task, true)
	want(chat, true)

	// A session that starts empty loses its marks, and the name under which its
	// words are kept has them.
	s.KeepMarks(ctx, chat, before)
	want(chat, false)
	want(before, true)
	// What stood under that name before is replaced.
	s.KeepMarks(ctx, chat, before)
	want(before, false)

	// A file that the bot wrote can hold such words, in any later session.
	if !s.MarkKept(ctx, later, outside.Source{Kind: "file", Label: "notes.md", BotID: b.ID}) {
		t.Error("the bot has read outside text")
	}
	want(later, true)
}

// The name of a sender that is made to look like two addresses stays one, and two
// mails that differ in their senders alone are two marks.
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
