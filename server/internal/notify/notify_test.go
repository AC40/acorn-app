package notify

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/store"
	"acorn/internal/store/storetest"
)

// A note that cannot be brought back (a full disk) is tried again a minute
// later, not at once and without end.
func TestSnoozeThatCannotEndWaits(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, storetest.File(t, filepath.Join(t.TempDir(), "a.db")), store.NewDevSealer())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	s := New(st, events.NewBus(10))
	n, err := s.Notify(ctx, "", "Look", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Snooze(ctx, n.ID, domain.Ptr(time.Now().Add(-time.Second))); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB().Exec(`CREATE TRIGGER full BEFORE UPDATE ON notifications BEGIN SELECT RAISE(ABORT, 'disk full'); END`); err != nil {
		t.Fatal(err)
	}
	if wait, err := s.endSnoozes(ctx); err == nil || wait != time.Minute {
		t.Fatalf("next try in %s, err %v", wait, err)
	}
	if _, err := st.DB().Exec(`DROP TRIGGER full`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.endSnoozes(ctx); err != nil {
		t.Fatal(err)
	}
	if n, err = st.Notification(ctx, n.ID); err != nil || n.SnoozedUntil != nil || n.Read {
		t.Fatalf("%+v %v", n, err)
	}
}

func TestSnoozedNoteComesBackOnce(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, storetest.File(t, filepath.Join(t.TempDir(), "a.db")), store.NewDevSealer())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	bus := events.NewBus(10)
	s := New(st, bus)
	n, err := s.Notify(ctx, "", "Hi", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	soon := time.Now().Add(20 * time.Second)
	if _, err := s.Snooze(ctx, "ghost", &soon); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("no such note: %v", err)
	}
	if n, err = s.Snooze(ctx, n.ID, &soon); err != nil || n.SnoozedUntil == nil {
		t.Fatalf("snoozed: %+v %v", n, err)
	}
	if d, err := s.endSnoozes(ctx); err != nil || d <= 0 || d > 20*time.Second {
		t.Errorf("sleeps %v (%v)", d, err)
	}
	if _, err := s.Snooze(ctx, n.ID, domain.Ptr(time.Now().Add(-time.Second))); err != nil {
		t.Fatal(err)
	}
	told := bus.Seq()
	if d, err := s.endSnoozes(ctx); err != nil || d != time.Minute || bus.Seq() != told+1 {
		t.Errorf("sleeps %v (%v), told %d times", d, err, bus.Seq()-told)
	}
	if n, err = st.Notification(ctx, n.ID); err != nil || n.SnoozedUntil != nil || n.Read || n.ReturnedAt == nil {
		t.Errorf("back: %+v %v", n, err)
	}
	if _, _ = s.endSnoozes(ctx); bus.Seq() != told+1 {
		t.Error("the note came back twice")
	}
}

func TestNotify(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, storetest.File(t, filepath.Join(t.TempDir(), "a.db")), store.NewDevSealer())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	now := domain.Now()
	if err := st.CreateBot(ctx, domain.Bot{ID: "bot", Handle: "ada", Name: "Ada", ThreadID: "thread", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	bus := events.NewBus(8)
	sub, _, _, _ := bus.Subscribe(0, 8)
	n, err := New(st, bus).Notify(ctx, "bot", "  "+strings.Repeat("ä", 500), " done \n", nil)
	if err != nil {
		t.Fatal(err)
	}
	if n.Body != "done" || utf8.RuneCountInString(n.Title) > 201 || !utf8.ValidString(n.Title) || n.Read {
		t.Errorf("note %+v", n)
	}
	saved, err := st.Notification(ctx, n.ID)
	if err != nil || saved.Title != n.Title {
		t.Errorf("saved %+v %v", saved, err)
	}
	ev := <-sub.C
	var sent domain.Notification
	if json.Unmarshal(ev.Data, &sent); ev.Type != events.TypeNotification || sent.ID != n.ID {
		t.Errorf("sent %s %+v", ev.Type, sent)
	}

	// What could not be saved is not announced.
	st.Close()
	if _, err := New(st, bus).Notify(ctx, "bot", "x", "y", nil); err == nil || bus.Seq() != 1 {
		t.Errorf("err %v, events %d", err, bus.Seq())
	}
}
