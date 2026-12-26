// Package offers keeps what the user looks at before they say yes to it: the
// content of a file or of an address. What was shown is then what is saved.
package offers

import (
	"slices"
	"sync"
	"time"
)

const (
	// TTL is how long an offer stays open.
	TTL = 30 * time.Minute
	// Most is how many are open at once: they lie in memory.
	Most = 3
)

// Shelf holds open offers by their id.
type Shelf[T any] struct {
	dropped func(T)

	mu   sync.Mutex
	open []*offer[T] // the oldest first
}

type offer[T any] struct {
	id    string
	value T
	end   *time.Timer
}

// New returns an empty shelf. dropped is told about each offer that leaves
// it: the time was over, newer ones took its place, or somebody dropped it.
// Two calls of it can run at the same time.
func New[T any](dropped func(T)) *Shelf[T] { return &Shelf[T]{dropped: dropped} }

// Put opens an offer. The oldest one goes when there are too many.
func (s *Shelf[T]) Put(id string, v T) {
	s.mu.Lock()
	s.open = append(s.open, &offer[T]{id, v, time.AfterFunc(TTL, func() { s.Drop(id) })})
	oldest := ""
	if len(s.open) > Most {
		oldest = s.open[0].id
	}
	s.mu.Unlock()
	if oldest != "" {
		s.Drop(oldest)
	}
}

// Get returns an open offer.
func (s *Shelf[T]) Get(id string) (v T, open bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if i := s.index(id); i >= 0 {
		return s.open[i].value, true
	}
	return v, false
}

// Drop closes an offer.
func (s *Shelf[T]) Drop(id string) {
	s.mu.Lock()
	i := s.index(id)
	if i < 0 {
		s.mu.Unlock()
		return
	}
	o := s.open[i]
	s.open = slices.Delete(s.open, i, i+1)
	s.mu.Unlock()
	o.end.Stop()
	s.dropped(o.value)
}

func (s *Shelf[T]) index(id string) int {
	return slices.IndexFunc(s.open, func(o *offer[T]) bool { return o.id == id })
}
