package acornclient

import (
	"testing"
	"time"
)

func TestRecorder(t *testing.T) {
	r := NewRecorder()
	r.Forbid("s3cret")
	r.Add(Event{Type: "item.created", Data: []byte(`{"id":"i1","threadId":"t1","kind":"assistant_message","text":"Hel"}`)})
	mark := r.Mark()
	r.Add(Event{Type: "item.delta", Data: []byte(`{"itemId":"i1","textDelta":"lo s3cret"}`)})
	if got := r.Streamed("t1"); len(got) != 1 || got[0] != "Hello s3cret" {
		t.Errorf("streamed %q", got)
	}
	if got := r.Streamed("t2"); len(got) != 0 {
		t.Errorf("another thread streamed %q", got)
	}
	if r.ForbiddenHits("s3cret") != 1 {
		t.Errorf("%d hits", r.ForbiddenHits("s3cret"))
	}
	go r.Add(Event{Type: "turn.completed"})
	any := func(Event) bool { return true }
	if ev, ok := r.WaitFor(t.Context(), mark, 5*time.Second, any); !ok || ev.Type != "turn.completed" {
		t.Errorf("waited for %v %v", ev.Type, ok)
	}
	if _, ok := r.WaitFor(t.Context(), r.Mark(), time.Millisecond, any); ok {
		t.Error("found an event before the mark")
	}
}
