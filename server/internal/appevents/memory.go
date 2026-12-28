package appevents

import (
	"slices"
	"time"
)

type Memory struct {
	Since time.Time `json:"since"`
	Keys  []string  `json:"keys,omitempty"`
}

const (
	maxKeys = 3000
	skew    = 2 * time.Minute
)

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
		case e.After != "" && !slices.Contains(m.Keys[:before], e.After):
		default:
			out = append(out, e)
		}
	}
	m.forgetOldest(events)
	return out
}

func (m *Memory) forgetOldest(stillListed []Event) {
	n := len(m.Keys) - maxKeys
	if n <= 0 {
		return
	}
	listed := map[string]bool{}
	for _, e := range stillListed {
		listed[e.Key] = true
		for _, k := range e.Alt {
			listed[k] = true
		}
	}
	m.Keys = slices.DeleteFunc(slices.Clone(m.Keys), func(k string) bool {
		if n <= 0 || listed[k] {
			return false
		}
		n--
		return true
	})
}
