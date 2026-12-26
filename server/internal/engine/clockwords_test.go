package engine

import (
	"testing"
	"time"
)

func TestClockWords(t *testing.T) {
	t.Parallel()
	loc := time.FixedZone("x", 3600)
	now := time.Date(2026, 12, 22, 22, 30, 0, 0, time.UTC) // 23:30 there
	if got := clockWords(now, now.Add(20*time.Minute), loc); got != "23:50" {
		t.Fatal(got)
	}
	if got := clockWords(now, now.Add(time.Hour), loc); got != "Wed 23 Dec 00:30" {
		t.Fatal(got)
	}
	if got := clockWords(now, now.Add(time.Hour), time.UTC); got != "23:30 UTC" {
		t.Fatal(got)
	}
}
