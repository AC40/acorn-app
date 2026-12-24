package meetings

import (
	"testing"
	"time"

	"acorn/internal/domain"
	"acorn/internal/store"
)

func TestAPauseIsNotPartOfTheLength(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	s := &Service{Now: func() time.Time { return now }}
	start := now
	r := store.MeetingRecord{Meeting: domain.Meeting{State: domain.MeetingLive, StartedAt: &start}}
	step := func(d time.Duration, state string) { now = now.Add(d); r.State = state; s.rest(&r) }
	step(7*time.Second, domain.MeetingPaused)
	if r.DurationMs != 7000 {
		t.Fatal(r.DurationMs)
	}
	step(time.Minute, domain.MeetingPaused)
	s.count(&r)
	if r.DurationMs != 7000 {
		t.Fatal("the clock runs in a pause", r.DurationMs)
	}
	step(0, domain.MeetingLive)
	now = now.Add(3 * time.Second)
	s.count(&r)
	if r.PausedMs != 60000 || r.DurationMs != 10000 || r.Work.PausedAt != nil {
		t.Fatal(r.PausedMs, r.DurationMs)
	}
	// It ends in a second pause: the pause counts, the length is the audio's matter.
	step(0, domain.MeetingPaused)
	r.EndedAt, r.DurationMs = &now, 10000
	step(5*time.Second, domain.MeetingProcessing)
	if r.PausedMs != 65000 || r.DurationMs != 10000 {
		t.Fatal(r.PausedMs, r.DurationMs)
	}
}

func TestACancelledCallIsNotInTheFuture(t *testing.T) {
	t.Parallel()
	join := time.Date(2026, 12, 23, 18, 0, 0, 0, time.UTC)
	end := join.Add(-2 * time.Hour)
	m := domain.Meeting{State: domain.MeetingCancelled, JoinAt: &join, EndedAt: &end}
	if !m.Begin().Equal(end) {
		t.Fatal(m.Begin())
	}
	m.State = domain.MeetingScheduled
	if !m.Begin().Equal(join) {
		t.Fatal(m.Begin())
	}
}
