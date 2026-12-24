package routines

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/features"
	"acorn/internal/notify"
	"acorn/internal/store"
)

func TestRoutinesTurnedOffRestAndComeBackWithoutLateRuns(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "a.db"), store.NewDevSealer())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	bus := events.NewBus(64)
	svc := New(st, bus, notify.New(st, bus), nil)
	enq := &fakeEnq{}
	svc.SetEnqueuer(enq)
	clock := mustTime("2026-12-17T10:00:00Z")
	svc.SetClock(func() time.Time { return clock })
	now := domain.Now()
	bot := domain.Bot{ID: domain.NewID(), Handle: "r", Name: "R", ThreadID: domain.NewID(), CreatedAt: now, UpdatedAt: now}
	if err := st.CreateBot(ctx, bot); err != nil {
		t.Fatal(err)
	}
	make := func(name, by string) domain.Routine {
		r, err := svc.Create(ctx, domain.RoutineInput{BotID: bot.ID, Name: name, Prompt: "x",
			Schedule: domain.Schedule{Type: "interval", EverySeconds: 600}, Enabled: true}, by)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	mine, kept := make("Mine", "user"), make("Brief", domain.CreatedByChief)
	set := func(on bool) {
		t.Helper()
		if _, err := features.Set(ctx, st, bus, map[string]bool{features.Routines: on}, func(f string, now bool) {
			if f != features.Routines || now != on {
				t.Fatalf("told %s %v", f, now)
			}
			if now {
				if err := svc.FeatureOn(ctx); err != nil {
					t.Fatal(err)
				}
			}
		}); err != nil {
			t.Fatal(err)
		}
	}
	set(false)
	clock = clock.Add(3 * time.Hour)
	svc.tick(ctx)
	if enq.count() != 1 || enq.last().RoutineID != kept.ID {
		t.Fatalf("only the routine of the chief runs: %+v", enq.runs)
	}
	var off *features.OffError
	if _, err := svc.RunNow(ctx, mine.ID); !errors.As(err, &off) {
		t.Fatalf("run now: %v", err)
	}
	set(true)
	svc.tick(ctx)
	if enq.count() != 1 {
		t.Fatalf("a late run: %+v", enq.last())
	}
	r, _ := svc.Get(ctx, mine.ID)
	if !r.Enabled || r.NextRunAt == nil || !r.NextRunAt.After(clock) || r.MissedRuns != nil {
		t.Fatalf("%+v", r)
	}
	clock = clock.Add(11 * time.Minute)
	svc.tick(ctx)
	if enq.count() != 3 {
		t.Fatalf("both run again: %d", enq.count())
	}
}
