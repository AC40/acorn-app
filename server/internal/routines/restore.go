package routines

import (
	"context"
	"time"

	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/store"
)

// lateGrace is how old a missed run may be to still run after a restore (a
// quick undo must not lose the run of that minute).
const lateGrace = 5 * time.Minute

// Restore brings a deleted routine back with its triggers, keys and runs.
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
	if err := settle(ctx, s.store, r, s.now(), rest{grace: lateGrace}); err != nil {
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

// BotRestored makes the routines of a restored bot ready to run again.
func (s *Service) BotRestored(ctx context.Context, botID string) {
	s.trigMu.Lock()
	defer s.trigMu.Unlock()
	rs, err := s.store.Routines(ctx, botID)
	if err != nil {
		s.log.Error("routines: restore", "bot", botID, "err", err)
		return
	}
	for _, r := range rs {
		if err := settle(ctx, s.store, r, s.now(), rest{grace: lateGrace}); err != nil {
			s.log.Error("routines: restore", "routine", r.ID, "err", err)
		}
		s.publish(ctx, r.ID)
	}
	s.poke()
}

// rest says how a routine was away and what still counts of that time.
type rest struct {
	// grace is how old a missed run may be to still run.
	grace time.Duration
	// watchesToo: watches start again from what they see now. Without it a
	// change since their last check is news.
	watchesToo bool
	// backup: the store went back in time, so what the paused triggers
	// remember is out of date, too.
	backup bool
}

// settle makes a routine that was away ready to run again. What happened
// meanwhile is the past: schedules go on at their next time, a one-time run
// whose time has passed is over, and app events count from now. A trigger that
// the server paused keeps its reason. In a running service, callers hold trigMu.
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
			startOver(t, now)
			err = st.SaveTriggerCheck(ctx, t.ID, t.Paused, t.State, "", now)
		}
		if err != nil {
			return err
		}
	}
	planNext(&r, ts, nil)
	r.UpdatedAt = now
	return st.UpdateRoutine(ctx, r)
}

// AfterBackup makes every routine ready after the server went back to a
// backup. Nothing that lies between the backup and now counts. It works on the
// database alone, before the server is there.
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
