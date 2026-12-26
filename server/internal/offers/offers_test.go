package offers

import (
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

func TestShelf(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var mu sync.Mutex // two offers can end at the same moment
		var gone []string
		s := New(func(v string) {
			mu.Lock()
			defer mu.Unlock()
			gone = append(gone, v)
		})
		s.Put("a", "A")
		time.Sleep(TTL - time.Second)
		if v, open := s.Get("a"); !open || v != "A" {
			t.Fatalf("%q %v", v, open)
		}
		time.Sleep(time.Second)
		synctest.Wait()
		if _, open := s.Get("a"); open || !slices.Equal(gone, []string{"A"}) {
			t.Fatalf("after its time: %v %v", open, gone)
		}

		gone = nil
		for _, id := range []string{"b", "c", "d", "e"} {
			s.Put(id, id)
		}
		if _, open := s.Get("b"); open || !slices.Equal(gone, []string{"b"}) {
			t.Fatalf("one too many: %v %v", open, gone)
		}
		s.Drop("d")
		s.Drop("d")
		time.Sleep(TTL)
		synctest.Wait()
		if !slices.Equal(gone[:2], []string{"b", "d"}) || len(gone) != 4 {
			t.Fatalf("each goes once: %v", gone)
		}
	})
}
