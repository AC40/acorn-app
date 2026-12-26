package store

import (
	"context"
	"testing"
	"time"

	"acorn/internal/domain"
)

func newMeeting(t *testing.T, s *Store, id, title string, at time.Time) MeetingRecord {
	t.Helper()
	r := MeetingRecord{Meeting: domain.Meeting{ID: id, BotID: "b1", Title: title, Source: domain.MeetingBot, State: domain.MeetingLive, StartedAt: &at, CreatedAt: at, UpdatedAt: at}}
	if err := s.CreateMeeting(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestMeetingLines(t *testing.T) {
	s, ctx := openTest(t), context.Background()
	now := domain.Now()
	r := newMeeting(t, s, "m1", "Budget round", now)
	seg := func(key, text string, start int64, final bool) domain.MeetingSegment {
		return domain.MeetingSegment{Key: key, SpeakerID: "a", StartMs: start, EndMs: start + 900, Text: text, Final: final}
	}
	c, err := s.PutSegments(ctx, "m1", []domain.MeetingSegment{seg("1", "Hello there", 0, true), seg("2", "we need", 1000, false)}, false)
	if err != nil || len(c.Segments) != 2 || c.Rev != 1 || c.Count != 2 {
		t.Fatalf("%+v %v", c, err)
	}
	// The same again changes nothing; the open line grows and closes.
	c, _ = s.PutSegments(ctx, "m1", []domain.MeetingSegment{seg("1", "Hello there", 0, true)}, false)
	if len(c.Segments) != 0 || c.Rev != 1 {
		t.Fatalf("a repeat changed something: %+v", c)
	}
	c, _ = s.PutSegments(ctx, "m1", []domain.MeetingSegment{seg("2", "we need Zürich numbers", 1000, true)}, false)
	if len(c.Segments) != 1 || c.Rev != 2 || c.Count != 2 {
		t.Fatalf("%+v", c)
	}
	hits, _, err := s.SearchMeetings(ctx, "zurich", "", 10)
	if err != nil || len(hits) != 1 || hits[0].Field != "transcript" || *hits[0].AtMs != 1000 {
		t.Fatalf("%+v %v", hits, err)
	}
	if hits, _, _ := s.SearchMeetings(ctx, "budget", "b1", 10); len(hits) != 1 || hits[0].Field != "title" {
		t.Fatalf("%+v", hits)
	}
	if hits, _, _ := s.SearchMeetings(ctx, "budget", "other", 10); len(hits) != 0 {
		t.Fatalf("%+v", hits)
	}
	// The user puts a line right: a later transcript leaves it alone, and
	// takes the others away.
	text := "We need the Zurich numbers."
	segs, _, _, _ := s.Segments(ctx, "m1", 0)
	if _, _, err := s.EditSegment(ctx, "m1", segs[1].ID, &text, nil); err != nil {
		t.Fatal(err)
	}
	c, err = s.PutSegments(ctx, "m1", []domain.MeetingSegment{seg("2", "wrong again", 1000, true), seg("n", "New line", 3000, true)}, true)
	if err != nil || len(c.Removed) != 1 || c.Count != 2 {
		t.Fatalf("%+v %v", c, err)
	}
	segs, removed, rev, _ := s.Segments(ctx, "m1", 3)
	if len(segs) != 1 || segs[0].Text != "New line" || len(removed) != 1 || rev != 4 {
		t.Fatalf("%+v %v %d", segs, removed, rev)
	}
	all, _, _, _ := s.Segments(ctx, "m1", 0)
	if len(all) != 2 || all[0].Text != text || !all[0].Edited {
		t.Fatalf("%+v", all)
	}
	// Notes are found too, and only as they are now.
	r.Notes.Markdown = "Decision: hire a plumber"
	if err := s.SaveMeeting(ctx, r); err != nil {
		t.Fatal(err)
	}
	r.Notes.Markdown = "Decision: hire a painter"
	_ = s.SaveMeeting(ctx, r)
	if hits, _, _ := s.SearchMeetings(ctx, "plumber", "", 10); len(hits) != 0 {
		t.Fatalf("old notes are found: %+v", hits)
	}
	if hits, _, _ := s.SearchMeetings(ctx, "painter", "", 10); len(hits) != 1 || hits[0].Field != "notes" {
		t.Fatalf("%+v", hits)
	}
}

// A client that was away hears that a line went, and that it is there again.
func TestRemovedLineComesBack(t *testing.T) {
	s, ctx := openTest(t), context.Background()
	newMeeting(t, s, "m1", "Budget round", domain.Now())
	put := func(rev int64, text string) SegmentChange {
		t.Helper()
		c, err := s.PutSegments(ctx, "m1", []domain.MeetingSegment{{Key: "1", SpeakerID: "a", EndMs: 900, Text: text, Final: true}}, false)
		if err != nil || c.Rev != rev {
			t.Fatalf("%q: %+v %v", text, c, err)
		}
		return c
	}
	found := func(want int) {
		t.Helper()
		if hits, _, err := s.SearchMeetings(ctx, "plumber", "", 10); err != nil || len(hits) != want {
			t.Fatalf("%d hits, want %d: %v", len(hits), want, err)
		}
	}
	id := put(1, "The plumber").Segments[0].ID
	if c := put(2, " "); len(c.Segments) != 0 || len(c.Removed) != 1 || c.Removed[0] != id || c.Count != 0 {
		t.Fatalf("%+v", c)
	}
	found(0)
	put(2, "") // Gone already: no new revision.
	if segs, removed, _, err := s.Segments(ctx, "m1", 1); err != nil || len(segs) != 0 || len(removed) != 1 {
		t.Fatalf("%+v %v %v", segs, removed, err)
	}
	if c := put(3, "The plumber"); len(c.Segments) != 1 || c.Segments[0].ID != id || len(c.Removed) != 0 || c.Count != 1 {
		t.Fatalf("%+v", c)
	}
	found(1)
	if segs, removed, _, err := s.Segments(ctx, "m1", 2); err != nil || len(segs) != 1 || segs[0].ID != id || len(removed) != 0 {
		t.Fatalf("%+v %v %v", segs, removed, err)
	}
}

func TestMeetingListAndTrash(t *testing.T) {
	s, ctx := openTest(t), context.Background()
	now := domain.Now()
	newMeeting(t, s, "old", "Old", now.Add(-time.Hour))
	r := newMeeting(t, s, "new", "New", now)
	r.State, r.ClientID = domain.MeetingDone, ""
	_ = s.SaveMeeting(ctx, r)
	if l, _ := s.Meetings(ctx, MeetingFilter{}); len(l) != 2 || l[0].ID != "new" {
		t.Fatalf("%+v", l)
	}
	if l, _ := s.Meetings(ctx, MeetingFilter{Phase: OpenMeetings}); len(l) != 1 || l[0].ID != "old" {
		t.Fatalf("%+v", l)
	}
	if l, _ := s.Meetings(ctx, MeetingFilter{Phase: EndedMeetings, Before: now}); len(l) != 0 {
		t.Fatalf("%+v", l)
	}
	_, _ = s.PutSegments(ctx, "new", []domain.MeetingSegment{{Key: "1", SpeakerID: "a", Text: "secret plan", Final: true}}, false)
	if err := s.PurgeMeeting(ctx, "new"); err != ErrNotFound {
		t.Fatalf("a live meeting was purged: %v", err)
	}
	if err := s.DeleteMeeting(ctx, "new", now); err != nil {
		t.Fatal(err)
	}
	if hits, _, _ := s.SearchMeetings(ctx, "secret", "", 10); len(hits) != 0 {
		t.Fatal("a deleted meeting is found")
	}
	if d, err := s.DeletedThings(ctx); err != nil || len(d) != 1 || d[0].Kind != "meeting" || d[0].Name != "New" {
		t.Fatalf("%+v %v", d, err)
	}
	if err := s.Unmark(ctx, domain.DeletedMeeting, "new"); err != nil {
		t.Fatal(err)
	}
	if hits, _, _ := s.SearchMeetings(ctx, "secret", "", 10); len(hits) != 1 {
		t.Fatal("a restored meeting is not found")
	}
	_ = s.DeleteMeeting(ctx, "new", now)
	if err := s.PurgeMeeting(ctx, "new"); err != nil {
		t.Fatal(err)
	}
	var n int
	_ = s.db.QueryRow(`SELECT (SELECT count(*) FROM meeting_segments) + (SELECT count(*) FROM meetings WHERE id = 'new')`).Scan(&n)
	if n != 0 {
		t.Fatalf("%d rows are left", n)
	}
}

func TestMeetingClientID(t *testing.T) {
	s, ctx := openTest(t), context.Background()
	now := domain.Now()
	r := MeetingRecord{Meeting: domain.Meeting{ID: "x", BotID: "b", Title: "T", State: domain.MeetingLive, CreatedAt: now, UpdatedAt: now}, ClientID: "c1"}
	if err := s.CreateMeeting(ctx, r); err != nil {
		t.Fatal(err)
	}
	r.ID = "y"
	if err := s.CreateMeeting(ctx, r); err != ErrConflict {
		t.Fatalf("%v", err)
	}
	if g, err := s.MeetingByClient(ctx, "c1"); err != nil || g.ID != "x" {
		t.Fatalf("%+v %v", g, err)
	}
}
