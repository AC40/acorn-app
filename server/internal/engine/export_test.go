package engine

import (
	"context"
	"maps"
	"slices"
)

func (e *Engine) LookAtTheClock() { e.pokeResume() }

func (e *Engine) Quiet(ctx context.Context) bool {
	for calm := 0; calm < 2; calm++ {
		e.tasks.beforeActorMu.Lock()
		e.mu.Lock()
		all := slices.Collect(maps.Values(e.actors))
		e.mu.Unlock()
		e.tasks.beforeActorMu.Unlock()
		for _, a := range all {
			if a.TaskID() != "" && a.currentTurnID() != "" {
				continue
			}
			empty := make(chan bool, 1)
			a.mu.Lock()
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
