package engine

import (
	"context"
	"maps"
	"slices"
)

// Quiet waits until no session has anything left to do. The turns of tasks
// that run are left alone: a test can hold them. It is false when ctx ends.
func (e *Engine) Quiet(ctx context.Context) bool {
	// A session that was looked at can get work from one that comes later in
	// the round, so a second round has to find nothing either.
	for calm := 0; calm < 2; calm++ {
		e.tasks.mu.Lock() // a task that ends has woken its owner when this is free
		e.mu.Lock()
		all := slices.Collect(maps.Values(e.actors))
		e.mu.Unlock()
		e.tasks.mu.Unlock()
		for _, a := range all {
			if a.TaskID() != "" && a.currentTurnID() != "" {
				continue
			}
			empty := make(chan bool, 1)
			a.mu.Lock()
			// It runs between two turns.
			a.controls = append(a.controls, func() {
				a.mu.Lock()
				defer a.mu.Unlock()
				empty <- len(a.queue) == 0
			})
			a.mu.Unlock()
			a.poke()
			select {
			case nothing := <-empty:
				if !nothing {
					calm = -1
				}
			case <-a.done:
			case <-ctx.Done():
				return false
			}
		}
	}
	return true
}
