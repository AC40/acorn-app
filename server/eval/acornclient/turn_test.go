package acornclient

import (
	"testing"

	"acorn/internal/domain"
)

func TestTurnFromEventsAndThread(t *testing.T) {
	r := NewRecorder()
	r.Add(Event{Type: "item.updated", Data: []byte(`{"id":"other","turnId":"t0"}`)})
	r.Add(Event{Type: "item.created", Data: []byte(`{"id":"i1"}`)}) // waits in the queue: no turn yet
	if id, ok := r.WaitTurnStart(t.Context(), "i1", 0, 0); ok {
		t.Fatalf("turn %q before it started", id)
	}
	r.Add(Event{Type: "item.updated", Data: []byte(`{"id":"i1","turnId":"t1"}`)})
	if id, ok := r.WaitTurnStart(t.Context(), "i1", 0, 0); !ok || id != "t1" {
		t.Fatalf("turn %q %v", id, ok)
	}
	r.Add(Event{Type: "turn.completed", Data: []byte(`{"turnId":"t0","status":"failed"}`)})
	if status, ok := r.WaitTurnEnd(t.Context(), "t1", 0, 0); ok {
		t.Fatalf("the end of another turn counts: %q", status)
	}
	r.Add(Event{Type: "turn.completed", Data: []byte(`{"turnId":"t1","status":"completed"}`)})
	if status, ok := r.WaitTurnEnd(t.Context(), "t1", 0, 0); !ok || status != "completed" {
		t.Fatalf("status %q %v", status, ok)
	}

	say := func(turn, text string) domain.Item {
		return domain.Item{TurnID: &turn, Kind: domain.KindAssistantMessage, Text: &text}
	}
	tool := domain.Item{TurnID: new("t1"), Kind: domain.KindToolCall, Data: []byte(`{"tool":"memory_save","status":"failed"}`)}
	turn := NewTurn([]domain.Item{say("t0", "old"), say("t1", "Working"), tool, say("t1", "Done"), say("t1", " ")}, "t1", "completed")
	if turn.Final != "Done" || len(turn.Texts) != 2 || len(turn.Items) != 4 {
		t.Fatalf("%+v", turn)
	}
	if len(turn.Tools()) != 1 || turn.UsedTool("memory_save") {
		t.Fatal("a failed call counts as a use")
	}
}
