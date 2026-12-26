package app

import (
	"context"
	"testing"
	"time"

	"acorn/internal/store"
)

// What still works in the background when the server stops can write its last
// words: the database closes after it.
func TestCloseWaitsForTheBackgroundWork(t *testing.T) {
	t.Parallel()
	a, err := New(t.Context(), Options{DataDir: t.TempDir(), Sealer: store.NewDevSealer()})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	last := context.DeadlineExceeded
	a.loops.Go(func() {
		time.Sleep(100 * time.Millisecond)
		last = a.Store.SetSetting(context.Background(), "last", "words")
	})
	a.Engine.Stop()
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	if last != nil {
		t.Error(last)
	}
}
