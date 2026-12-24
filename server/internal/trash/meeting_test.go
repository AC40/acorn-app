package trash

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/store"
)

// The sound of a meeting goes before its row, so that nothing stays on the
// disk that nobody can find; a meeting that is not deleted keeps it.
func TestPurgeOfAMeeting(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "acorn.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	s := New(st, events.NewBus(10), nil, nil, nil, nil, nil)
	var dropped, back int
	var fail error
	s.DropMeeting = func(string) error { dropped++; return fail }
	s.MeetingBack = func(context.Context, string) { back++ }
	now := time.Now()
	if err := st.CreateMeeting(ctx, store.MeetingRecord{Meeting: domain.Meeting{ID: "m", BotID: "b", Title: "T", State: domain.MeetingDone, CreatedAt: now, UpdatedAt: now}}); err != nil {
		t.Fatal(err)
	}
	if err := s.Purge(ctx, domain.DeletedMeeting, "m"); !errors.Is(err, store.ErrNotFound) || dropped != 0 {
		t.Fatalf("%v, dropped %d", err, dropped)
	}
	_ = st.DeleteMeeting(ctx, "m", now)
	if _, err := s.Restore(ctx, domain.DeletedMeeting, "m"); err != nil || back != 1 {
		t.Fatal(err, back)
	}
	_ = st.DeleteMeeting(ctx, "m", now)
	fail = errors.New("the disk does not want to")
	if err := s.Purge(ctx, domain.DeletedMeeting, "m"); err == nil {
		t.Fatal("no error")
	}
	if m, err := st.AnyMeeting(ctx, "m"); err != nil || !m.Deleted {
		t.Fatal("the row went although the files are there")
	}
	fail = nil
	if err := s.Purge(ctx, domain.DeletedMeeting, "m"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AnyMeeting(ctx, "m"); !errors.Is(err, store.ErrNotFound) {
		t.Fatal(err)
	}
}
