package appevents

import (
	"slices"
	"time"
)

// Memory is what a trigger remembers between two checks, so that each event
// counts once, also after a restart. It is kept as JSON.
type Memory struct {
	// Since is the first check. What happened before it is old.
	Since time.Time `json:"since"`
	// Keys of the events seen, the newest last.
	Keys []string `json:"keys,omitempty"`
}

const (
	// maxKeys is well above what one check can bring (a few hundred), so a
	// key is not forgotten while its event is still in a list.
	maxKeys = 3000
	// skew is how far the clock of an app may be behind ours.
	skew = 2 * time.Minute
)

// Take returns the events that are new and remembers them. The first call
// returns none: a new trigger does not run for the past.
func (m *Memory) Take(events []Event, now time.Time) []Event {
	first := m.Since.IsZero()
	if first {
		m.Since = now
	}
	seen := make(map[string]bool, len(m.Keys))
	for _, k := range m.Keys {
		seen[k] = true
	}
	before := len(m.Keys)
	var out []Event
	for _, e := range events {
		if e.Key == "" || seen[e.Key] || slices.ContainsFunc(e.Alt, func(k string) bool { return seen[k] }) {
			continue
		}
		seen[e.Key] = true
		m.Keys = append(m.Keys, e.Key)
		switch {
		case first:
		case !e.At.IsZero() && e.At.Before(m.Since.Add(-skew)):
			// An old thing that came back into a list.
		case e.After != "" && !slices.Contains(m.Keys[:before], e.After):
		default:
			out = append(out, e)
		}
	}
	if n := len(m.Keys) - maxKeys; n > 0 {
		m.Keys = slices.Clone(m.Keys[n:])
	}
	return out
}
