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

type Recorder struct {
	mu        sync.Mutex
	events    []Event
	arrived   chan struct{}
	forbidden map[string]int
	streams   map[string]*stream
}

type stream struct {
	threadID string
	text     strings.Builder
}

func NewRecorder() *Recorder {
	return &Recorder{arrived: make(chan struct{}, 1), forbidden: map[string]int{}, streams: map[string]*stream{}}
}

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

func (r *Recorder) Forbid(s string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.forbidden[s] += 0
}

func (r *Recorder) ForbiddenHits(s string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.forbidden[s]
}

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

func (r *Recorder) Mark() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.events)
}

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
