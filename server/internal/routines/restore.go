package routines

import (
	"context"
	"time"

	"acorn/internal/domain"
	"acorn/internal/events"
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
	if err := s.resume(ctx, id); err != nil {
		return domain.Routine{}, err
	}
	out, err := s.load(ctx, id)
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
		if err := s.resume(ctx, r.ID); err != nil {
			s.log.Error("routines: restore", "routine", r.ID, "err", err)
		}
		s.publish(ctx, r.ID)
	}
	s.poke()
}

// resume moves the schedules of a routine that was away on to their next
// time, so that runs it missed do not all start at once. A one-time
// schedule whose time has passed switches a routine off that has no other
// trigger. Callers hold trigMu.
func (s *Service) resume(ctx context.Context, id string) error {
	r, err := s.store.Routine(ctx, id)
	if err != nil {
		return err
	}
	ts, err := s.store.RoutineTriggers(ctx, id)
	if err != nil {
		return err
	}
	now := s.now()
	for i := range ts {
		t := &ts[i]
		if t.Type == domain.TriggerEvent {
			if t.Paused {
				continue
			}
			// The mail of the days it was away is no news: it starts from now.
			t.State = domain.TriggerState{LastFiredAt: t.State.LastFiredAt, NextRunAt: &now}
			if err := s.store.SaveTriggerCheck(ctx, t.ID, false, t.State, "", now); err != nil {
				return err
			}
			continue
		}
		due := t.State.NextRunAt
		if due == nil || now.Sub(*due) < lateGrace {
			continue
		}
		switch {
		case t.Type == domain.TriggerSchedule && t.Schedule != nil && t.Schedule.Type == domain.ScheduleOnce:
			t.Paused = true
			t.State.NextRunAt = nil
			if len(ts) == 1 {
				r.Enabled = false
				t.Paused = false
				// Recorded as done, or the scheduler would run it late.
				t.State.LastFiredAt = due
			}
		case t.Type == domain.TriggerSchedule && t.Schedule != nil:
			t.State.NextRunAt = Next(*t.Schedule, now, &now)
		default:
			continue // a watch checks again now: a change since then is news
		}
		if err := s.store.UpdateTriggerState(ctx, t.ID, t.Paused, t.State, now); err != nil {
			return err
		}
	}
	r.NextRunAt = nextOf(r, ts)
	r.UpdatedAt = now
	return s.store.UpdateRoutine(ctx, r)
}

// AfterBackup makes every routine ready after the server went back to a
// backup. Nothing that lies between the backup and now counts: schedules go
// on at their next time, a one-time run whose time has passed is over, and
// watches and app events start again from what they see now.
func (s *Service) AfterBackup(ctx context.Context) error {
	s.trigMu.Lock()
	defer s.trigMu.Unlock()
	rs, err := s.store.Routines(ctx, "")
	if err != nil {
		return err
	}
	now := s.now()
	for _, r := range rs {
		ts, err := s.store.RoutineTriggers(ctx, r.ID)
		if err != nil {
			return err
		}
		once := len(ts) > 0
		for i := range ts {
			t := &ts[i]
			if t.Type != domain.TriggerSchedule || t.Schedule == nil {
				once = once && t.Type == domain.TriggerSchedule
				t.State = domain.TriggerState{LastFiredAt: t.State.LastFiredAt, PausedReason: t.State.PausedReason, PausedItemID: t.State.PausedItemID}
				if err := s.store.SaveTriggerCheck(ctx, t.ID, t.Paused, t.State, "", now); err != nil {
					return err
				}
				continue
			}
			due := t.State.NextRunAt
			if t.Schedule.Type != domain.ScheduleOnce {
				once = false
				t.State.NextRunAt = Next(*t.Schedule, now, &now)
			} else if t.Schedule.At != nil && !t.Schedule.At.After(now) {
				t.State.NextRunAt = nil
				if t.State.LastFiredAt == nil { // or the scheduler would run it late
					if due == nil {
						due = t.Schedule.At
					}
					t.State.LastFiredAt = due
				}
			} else {
				once = false // still to come
			}
			if err := s.store.UpdateTriggerState(ctx, t.ID, t.Paused, t.State, now); err != nil {
				return err
			}
		}
		if once {
			r.Enabled = false
		}
		r.NextRunAt = nextOf(r, ts)
		r.UpdatedAt = now
		if err := s.store.UpdateRoutine(ctx, r); err != nil {
			return err
		}
	}
	return nil
}
