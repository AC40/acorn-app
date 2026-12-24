package meetings

import (
	"encoding/json"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"acorn/internal/events"
)

// One missed answer is a busy server, two are a joiner that is down; and the
// apps hear of every change, also of one that a request of an app found.
func TestOneMissedAnswerIsNotDown(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	var down atomic.Bool
	front(t, r, func(w http.ResponseWriter, q *http.Request, next http.Handler) {
		if down.Load() {
			w.WriteHeader(502)
			return
		}
		next.ServeHTTP(w, q)
	})
	state := func() string {
		r.s.setup.mu.Lock()
		r.s.setup.checkedAt = time.Time{}.Add(time.Hour) // long ago
		r.s.setup.mu.Unlock()
		return r.call("GET", "/api/meetings/setup", nil, 200)["joiner"].(map[string]any)["state"].(string)
	}
	if s := state(); s != "ready" {
		t.Fatal(s)
	}
	bus := r.s.Bus.(*events.Bus)
	sub, _, _, _ := bus.Subscribe(0, 100)
	defer sub.Close()
	down.Store(true)
	if s := state(); s != "ready" {
		t.Fatal("one miss: " + s)
	}
	if s := state(); s != "unreachable" {
		t.Fatal("two misses: " + s)
	}
	down.Store(false)
	if s := state(); s != "ready" {
		t.Fatal("it is back: " + s)
	}
	limit := time.After(10 * time.Second)
	for _, want := range []string{"unreachable", "ready"} {
		for got := ""; got != want; {
			select {
			case e := <-sub.C:
				var set Setup
				if e.Type == events.TypeMeetingsSetup && json.Unmarshal(e.Data, &set) == nil {
					got = set.Joiner.State
				}
			case <-limit:
				t.Fatal("the apps did not hear: " + want)
			}
		}
	}
}
