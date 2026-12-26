package routines

import (
	"context"
	"encoding/json"
	"fmt"

	"acorn/internal/domain"
)

// RetryRun runs a routine again for a run that failed: with the same cause
// and context (the webhook's request, the change that was seen). prepare
// gets the id of the new run before the bot does.
func (s *Service) RetryRun(ctx context.Context, runID string, prepare func(newRunID string)) (domain.RoutineRun, error) {
	s.trigMu.Lock()
	defer s.trigMu.Unlock()
	old, err := s.store.RoutineRun(ctx, runID)
	if err != nil {
		return old, err
	}
	r, err := s.store.Routine(ctx, old.RoutineID)
	if err != nil {
		return old, err
	}
	run := domain.RoutineRun{Trigger: old.Trigger, Detail: old.Detail, ScheduledFor: old.ScheduledFor, Senders: old.Senders}
	if old.ItemID != nil {
		// Without its cause the bot would get only the prompt, and work on nothing.
		it, err := s.store.Item(ctx, *old.ItemID)
		if err != nil {
			return old, fmt.Errorf("the cause of the run cannot be read: %w", err)
		}
		var d domain.RoutineRunData
		if err := json.Unmarshal(it.Data, &d); err != nil {
			return old, fmt.Errorf("the cause of the run cannot be read: %w", err)
		}
		run.Context = domain.Deref(d.Context)
	}
	run.ID = domain.NewID()
	prepare(run.ID)
	return s.fire(ctx, r, run, nil, effects{})
}
