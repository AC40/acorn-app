package acornclient

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"sync"
	"time"

	"acorn/internal/domain"
)

// Recorder keeps the events of a server for tests, which look for what
// happened after a moment and for what must never have been sent.
type Recorder struct {
	mu        sync.Mutex
	events    []Event // without text deltas
	arrived   chan struct{}
	forbidden map[string]int     // strings that must never be sent → hits
	streams   map[string]*stream // item id → text the clients saw streaming
}

// stream is the text of one assistant message as clients saw it arrive.
type stream struct {
	threadID string
	text     strings.Builder
}

// NewRecorder makes a recorder without events.
func NewRecorder() *Recorder {
	return &Recorder{arrived: make(chan struct{}, 1), forbidden: map[string]int{}, streams: map[string]*stream{}}
}

// Add takes an event from the client.
func (r *Recorder) Add(ev Event) {
	r.mu.Lock()
	for s := range r.forbidden {
		if bytes.Contains(ev.Data, []byte(s)) {
			r.forbidden[s]++
		}
	}
	switch ev.Type {
	case "item.created":
		var it domain.Item
		if json.Unmarshal(ev.Data, &it) == nil && it.Kind == domain.KindAssistantMessage {
			st := &stream{threadID: it.ThreadID}
			st.text.WriteString(domain.Deref(it.Text))
			r.streams[it.ID] = st
		}
	case "item.delta":
		var d struct {
			ItemID    string `json:"itemId"`
			TextDelta string `json:"textDelta"`
		}
		if json.Unmarshal(ev.Data, &d) == nil && r.streams[d.ItemID] != nil {
			r.streams[d.ItemID].text.WriteString(d.TextDelta)
		}
	}
	if ev.Type != "item.delta" {
		r.events = append(r.events, ev)
	}
	r.mu.Unlock()
	select {
	case r.arrived <- struct{}{}:
	default:
	}
}

// Forbid registers a string that must never be sent to an app.
func (r *Recorder) Forbid(s string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.forbidden[s] += 0
}

// ForbiddenHits says how many events held s.
func (r *Recorder) ForbiddenHits(s string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.forbidden[s]
}

// Streamed returns the text of every assistant message of a thread as it
// streamed to clients (before any later correction of the item).
func (r *Recorder) Streamed(threadID string) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for _, st := range r.streams {
		if st.threadID == threadID {
			out = append(out, st.text.String())
		}
	}
	return out
}

// Mark returns the current event index; WaitFor scans from it.
func (r *Recorder) Mark() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.events)
}

// WaitFor waits for an event from index from that matches pred.
func (r *Recorder) WaitFor(ctx context.Context, from int, timeout time.Duration, pred func(Event) bool) (Event, bool) {
	deadline := time.Now().Add(timeout)
	i := from
	for {
		r.mu.Lock()
		for ; i < len(r.events); i++ {
			if pred(r.events[i]) {
				ev := r.events[i]
				r.mu.Unlock()
				return ev, true
			}
		}
		r.mu.Unlock()
		left := time.Until(deadline)
		if left <= 0 || ctx.Err() != nil {
			return Event{}, false
		}
		select {
		case <-r.arrived:
		case <-ctx.Done():
		case <-time.After(min(left, 500*time.Millisecond)):
		}
	}
}
