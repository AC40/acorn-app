package routines

import (
	"context"

	"acorn/internal/domain"
	"acorn/internal/features"
)

// featureOff reports that a routine rests because the user has turned
// Routines off. What Acorn runs for a chief of staff has its own switch.
func (s *Service) featureOff(ctx context.Context, r domain.Routine) bool {
	return r.CreatedBy != domain.CreatedByChief && !features.On(ctx, s.store, features.Routines)
}

// FeatureOn takes the routines up again after Routines were turned off. What
// happened meanwhile is the past: no late runs, no old events.
func (s *Service) FeatureOn(ctx context.Context) error {
	s.trigMu.Lock()
	defer s.trigMu.Unlock()
	defer s.poke()
	list, err := s.store.Routines(ctx, "")
	if err != nil {
		return err
	}
	now := s.now()
	for _, r := range list {
		if !r.Enabled || r.CreatedBy == domain.CreatedByChief {
			continue
		}
		ts, err := s.store.RoutineTriggers(ctx, r.ID)
		if err != nil {
			return err
		}
		for i, t := range ts {
			switch {
			case t.Type == domain.TriggerSchedule && t.Schedule != nil && t.State.NextRunAt != nil && t.State.NextRunAt.Before(now):
				ts[i].State.NextRunAt = Next(*t.Schedule, now, &now)
			case t.Type == domain.TriggerEvent:
				ts[i].State = domain.TriggerState{LastFiredAt: t.State.LastFiredAt, NextRunAt: &now}
				_ = s.store.SetTriggerBaseline(ctx, t.ID, "")
			case t.Type == domain.TriggerWatch:
				// The first check only notes how it looks now.
				ts[i].State.HasBaseline, ts[i].State.NextRunAt = false, &now
				_ = s.store.SetTriggerBaseline(ctx, t.ID, "")
			default:
				continue
			}
			if err := s.store.UpdateTriggerState(ctx, t.ID, t.Paused, ts[i].State, now); err != nil {
				return err
			}
		}
		r.NextRunAt = nextOf(r, ts)
		if r.NextRunAt == nil && onlyOnce(ts) {
			r.Enabled = false // its one time is over
		}
		r.UpdatedAt = now
		if err := s.store.UpdateRoutine(ctx, r); err != nil {
			return err
		}
		s.publish(ctx, r.ID)
	}
	return nil
}
