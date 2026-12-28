package offers

import (
	"slices"
	"sync"
	"time"
)

const (
	TTL  = 30 * time.Minute
	Most = 3
)

type Shelf[T any] struct {
	dropped func(T)

	mu   sync.Mutex
	open []*offer[T]
}

type offer[T any] struct {
	id    string
	value T
	end   *time.Timer
}

func New[T any](droppedConcurrently func(T)) *Shelf[T] {
	return &Shelf[T]{dropped: droppedConcurrently}
}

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

func (s *Shelf[T]) Get(id string) (v T, open bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if i := s.index(id); i >= 0 {
		return s.open[i].value, true
	}
	return v, false
}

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
