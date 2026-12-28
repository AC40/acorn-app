package routines

import (
	"context"
	"encoding/json"
	"fmt"

	"acorn/internal/domain"
)

func (s *Service) RetryRun(ctx context.Context, runID string, beforeEnqueue func(newRunID string)) (domain.RoutineRun, error) {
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
	beforeEnqueue(run.ID)
	return s.fireLocked(ctx, r, run, nil, effects{})
}
