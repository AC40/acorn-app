package routines

import (
	"context"
	"time"

	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/store"
)

const lateGrace = 5 * time.Minute

func (s *Service) Restore(ctx context.Context, id string) (domain.Routine, error) {
	s.trigMu.Lock()
	defer s.trigMu.Unlock()
	if err := s.store.Unmark(ctx, domain.DeletedRoutine, id); err != nil {
		return domain.Routine{}, err
	}
	r, err := s.store.Routine(ctx, id)
	if err != nil {
		return r, err
	}
	if err := s.settleLocked(ctx, r, s.now(), rest{grace: lateGrace}); err != nil {
		return r, err
	}
	out, err := s.Get(ctx, id)
	if err != nil {
		return out, err
	}
	s.bus.Publish(events.TypeRoutineUpdated, out)
	s.poke()
	return out, nil
}

func (s *Service) BotRestored(ctx context.Context, botID string) {
	s.trigMu.Lock()
	defer s.trigMu.Unlock()
	rs, err := s.store.Routines(ctx, botID)
	if err != nil {
		s.log.Error("routines: restore", "bot", botID, "err", err)
		return
	}
	for _, r := range rs {
		if err := s.settleLocked(ctx, r, s.now(), rest{grace: lateGrace}); err != nil {
			s.log.Error("routines: restore", "routine", r.ID, "err", err)
		}
		s.publish(ctx, r.ID)
	}
	s.poke()
}

type rest struct {
	grace      time.Duration
	watchesToo bool
	backup     bool
}

func (s *Service) settleLocked(ctx context.Context, r domain.Routine, now time.Time, away rest) error {
	return settle(ctx, s.store, r, now, away)
}

func settle(ctx context.Context, st *store.Store, r domain.Routine, now time.Time, away rest) error {
	ts, err := st.RoutineTriggers(ctx, r.ID)
	if err != nil {
		return err
	}
	for i := range ts {
		t := &ts[i]
		if due := t.State.NextRunAt; t.Schedule != nil && due != nil && due.Before(now.Add(-away.grace)) {
			passOver(t, now)
			err = st.UpdateTriggerState(ctx, t.ID, t.Paused, t.State, now)
		} else if (t.Event != nil || t.Watch != nil && away.watchesToo) && (!t.Paused || away.backup) {
			var baseline string
			t.State, baseline = startOver(t.State, now)
			err = st.SaveTriggerCheck(ctx, t.ID, t.Paused, t.State, baseline, now)
		}
		if err != nil {
			return err
		}
	}
	planNext(&r, ts, nil)
	r.UpdatedAt = now
	return st.UpdateRoutine(ctx, r)
}

func AfterBackup(ctx context.Context, st *store.Store, now time.Time) error {
	rs, err := st.Routines(ctx, "")
	if err != nil {
		return err
	}
	for _, r := range rs {
		if err := settle(ctx, st, r, now, rest{watchesToo: true, backup: true}); err != nil {
			return err
		}
	}
	return nil
}
