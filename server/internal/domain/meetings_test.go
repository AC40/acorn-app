package domain

import (
	"testing"
	"time"
)

func TestACancelledCallIsNotInTheFuture(t *testing.T) {
	t.Parallel()
	join := time.Date(2026, 12, 23, 18, 0, 0, 0, time.UTC)
	end := join.Add(-2 * time.Hour)
	m := Meeting{State: MeetingCancelled, JoinAt: &join, EndedAt: &end}
	if !m.Begin().Equal(end) {
		t.Fatal(m.Begin())
	}
	m.State = MeetingScheduled
	if !m.Begin().Equal(join) {
		t.Fatal(m.Begin())
	}
}
