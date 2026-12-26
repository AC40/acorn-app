package engine

import (
	"context"
	"testing"

	"acorn/internal/domain"
)

// A question is not an approval; with both open, the approval counts.
func TestWaitingWords(t *testing.T) {
	t.Parallel()
	a := newActor(&Engine{}, domain.ChatSession("b"), context.Background())
	a.state, a.turn, a.approvals = domain.StateWorking, &turnState{id: "t"}, map[string]bool{"q": true}
	if s := a.statusLocked(); s.State != domain.StateWaitingApproval || *s.Detail != "Waiting for your answer" {
		t.Fatalf("%s %s", s.State, *s.Detail)
	}
	a.approvals["a"] = false
	if s := a.statusLocked(); *s.Detail != "Waiting for your approval" {
		t.Fatal(*s.Detail)
	}
	delete(a.approvals, "a")
	delete(a.approvals, "q")
	if s := a.statusLocked(); s.State != domain.StateWorking {
		t.Fatal(s.State)
	}
}
