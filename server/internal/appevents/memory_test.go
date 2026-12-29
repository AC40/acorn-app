package appevents

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestMemoryTakesEachEventOnce(t *testing.T) {
	t0 := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	ev := func(k string, at time.Time) Event { return Event{Key: k, At: at} }
	var m Memory
	if got := m.Take([]Event{ev("a", t0.Add(-time.Hour))}, t0); len(got) != 0 {
		t.Fatalf("the past started a run: %v", got)
	}
	list := []Event{ev("a", t0), ev("b", t0.Add(time.Minute)), ev("b", t0.Add(time.Minute)),
		ev("old", t0.Add(-48*time.Hour)), ev("c", t0.Add(time.Minute))}
	got := m.Take(list, t0.Add(2*time.Minute))
	var keys []string
	for _, e := range got {
		keys = append(keys, e.Key)
	}
	if strings.Join(keys, " ") != "b c" {
		t.Fatalf("took %v", keys)
	}
	if again := m.Take(list, t0.Add(3*time.Minute)); len(again) != 0 {
		t.Fatalf("again %v", again)
	}
	for i := range maxKeys + 10 {
		m.Take([]Event{ev(fmt.Sprint("n", i), t0.Add(time.Hour))}, t0)
	}
	if len(m.Keys) != maxKeys {
		t.Fatalf("%d keys", len(m.Keys))
	}
}

func TestAnEventThatIsStillListedIsNotForgotten(t *testing.T) {
	t0 := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	var m Memory
	m.Take(nil, t0)
	list := make([]Event, maxKeys+10)
	for i := range list {
		list[i] = Event{Key: fmt.Sprint("n", i), At: t0}
	}
	if got := m.Take(list, t0); len(got) != len(list) {
		t.Fatalf("took %d", len(got))
	}
	if again := m.Take(list, t0); len(again) != 0 {
		t.Fatalf("%d events came twice", len(again))
	}
}
