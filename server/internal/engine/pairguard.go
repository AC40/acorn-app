package engine

import (
	"errors"
	"sort"
	"sync"
	"time"
)

// ErrBotRateLimit is returned when two bots exchange too many messages in a
// short time (D15, after OpenClaw's loop guard).
var ErrBotRateLimit = errors.New("these two bots exchanged too many messages in the last minute; wait a minute before messaging again")

const (
	pairWindow   = 60 * time.Second
	pairMax      = 20
	pairCooldown = 60 * time.Second
)

// pairGuard limits messages per unordered bot pair.
type pairGuard struct {
	mu       sync.Mutex
	sent     map[string][]time.Time
	cooldown map[string]time.Time
}

func pairKey(a, b string) string {
	p := []string{a, b}
	sort.Strings(p)
	return p[0] + "|" + p[1]
}

// allow records one message from a to b at now and reports whether it may go.
func (g *pairGuard) allow(a, b string, now time.Time) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.sent == nil {
		g.sent, g.cooldown = map[string][]time.Time{}, map[string]time.Time{}
	}
	k := pairKey(a, b)
	if until, ok := g.cooldown[k]; ok {
		if now.Before(until) {
			return false
		}
		delete(g.cooldown, k)
	}
	kept := g.sent[k][:0]
	for _, t := range g.sent[k] {
		if now.Sub(t) < pairWindow {
			kept = append(kept, t)
		}
	}
	if len(kept) >= pairMax {
		g.cooldown[k] = now.Add(pairCooldown)
		g.sent[k] = nil
		return false
	}
	g.sent[k] = append(kept, now)
	return true
}
