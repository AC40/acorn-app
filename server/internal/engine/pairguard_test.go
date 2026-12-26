package engine

import (
	"testing"
	"time"
)

func TestPairGuard(t *testing.T) {
	t.Parallel()
	var g pairGuard
	now := time.Unix(1000, 0)
	for i := 0; i < pairMax; i++ {
		if !g.allow("a", "b", now) {
			t.Fatalf("message %d blocked", i)
		}
	}
	if g.allow("b", "a", now) {
		t.Fatal("21st message in the window must be blocked (pair is unordered)")
	}
	if !g.allow("a", "c", now) {
		t.Fatal("other pairs are not affected")
	}
	if g.allow("a", "b", now.Add(59*time.Second)) {
		t.Fatal("cooldown must hold for 60s")
	}
	if !g.allow("a", "b", now.Add(61*time.Second)) {
		t.Fatal("allowed again after cooldown")
	}
}
