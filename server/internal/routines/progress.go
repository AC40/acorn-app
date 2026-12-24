package routines

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"acorn/internal/domain"
	"acorn/internal/usertz"
)

// This file holds what a routine keeps track of between runs: missed runs,
// failures in a row, its end, and what it reported.

const (
	// MissedGrace is how late a scheduled run may start and still count as
	// on time. Later than that, the server was off when it was due.
	MissedGrace = 3 * time.Minute
	// MaxRunFailures is how many failed runs in a row pause a schedule.
	MaxRunFailures = 5
	// maxMissedCount bounds the counting of missed runs.
	maxMissedCount = 10000
	// MaxRunsLimit is the largest number of runs a routine can end after.
	MaxRunsLimit = 10000
	// maxReport is how much of a report is remembered.
	maxReport = 1200
)

// --- options ---

func (s *Service) checkOptions(o *domain.RoutineOptions, enabled bool, now time.Time) error {
	switch o.Missed {
	case "", domain.MissedRunOnce, domain.MissedSkip, domain.MissedTell:
	default:
		return invalid("missed must be run_once, skip or tell")
	}
	if o.MaxRuns < 0 || o.MaxRuns > MaxRunsLimit {
		return invalid("the number of runs must be between 1 and %d", MaxRunsLimit)
	}
	if enabled && o.EndsAt != nil && !o.EndsAt.After(now) {
		return invalid("the end date has passed. Choose a later date, or remove it")
	}
	if o.Brain != nil {
		if o.Brain.Kind == "" {
			o.Brain = nil
			return nil
		}
		if c, ok := s.enqueuer().(interface{ CanRun(domain.Brain) bool }); ok && !c.CanRun(*o.Brain) {
			return invalid("no installed brain can run the model of this routine")
		}
	}
	return nil
}

// patchOptions applies the options and the on/off switch of a patch.
func (s *Service) patchOptions(r *domain.Routine, p domain.RoutinePatch) error {
	wasOn, oldMax := r.Enabled, r.MaxRuns
	if p.Enabled != nil {
		r.Enabled = *p.Enabled
	}
	p.RoutineOptionsPatch.Apply(&r.RoutineOptions)
	if err := s.checkOptions(&r.RoutineOptions, r.Enabled, s.now()); err != nil {
		return err
	}
	if r.MaxRuns != oldMax && (oldMax == 0 || r.MaxRuns <= r.RunCount) {
		r.RunCount = 0 // the new number counts from now
	}
	if r.Enabled && !wasOn {
		r.EndedAt, r.EndedReason, r.MissedRuns = nil, "", nil
		if r.MaxRuns > 0 && r.RunCount >= r.MaxRuns {
			r.RunCount = 0
		}
	}
	return nil
}

// --- the end ---

// hideAfterEnd takes away next times that lie after the end date.
func hideAfterEnd(r domain.Routine, ts []domain.Trigger) {
	if r.EndsAt == nil {
		return
	}
	for i := range ts {
		if at := ts[i].State.NextRunAt; at != nil && at.After(*r.EndsAt) {
			ts[i].State.NextRunAt = nil
		}
	}
}

// endIfDone switches a routine off after its last run: the number of runs
// is reached, or its schedules have no run left before the end date.
func endIfDone(r *domain.Routine, ts []domain.Trigger, now time.Time) {
	if !r.Enabled {
		return
	}
	switch {
	case r.MaxRuns > 0 && r.RunCount >= r.MaxRuns:
		r.EndedReason = domain.EndedRuns
	case r.EndsAt != nil && onlyActiveSchedules(ts) && r.NextRunAt == nil:
		r.EndedReason = domain.EndedDate
	default:
		return
	}
	r.Enabled, r.NextRunAt, r.EndedAt = false, nil, &now
}

func onlyActiveSchedules(ts []domain.Trigger) bool {
	for _, t := range ts {
		if t.Type != domain.TriggerSchedule || t.Paused {
			return false
		}
	}
	return len(ts) > 0
}

// noteEnd says in the thread that the routine ended, once its last run is over.
func (s *Service) noteEnd(ctx context.Context, r domain.Routine, run domain.RoutineRun) {
	// The store keeps a run's start in milliseconds, the end keeps nanoseconds.
	if r.EndedAt == nil || run.Trigger == domain.TriggerManual || r.EndedAt.UnixMilli() != run.StartedAt.UnixMilli() {
		return
	}
	s.postEnd(ctx, r)
}

func (s *Service) postEnd(ctx context.Context, r domain.Routine) {
	text := r.Name + " has ended: its end date is reached."
	if r.EndedReason == domain.EndedRuns {
		text = fmt.Sprintf("%s has ended: it ran %d times.", r.Name, r.RunCount)
		if r.RunCount == 1 {
			text = r.Name + " has ended: it ran once."
		}
	}
	s.postNotice(ctx, r, text, domain.RoutineNoticeData{Event: domain.NoticeEnded, Count: r.RunCount, Quiet: true})
}

func (s *Service) postNotice(ctx context.Context, r domain.Routine, text string, d domain.RoutineNoticeData) *string {
	enq := s.enqueuer()
	if enq == nil {
		return nil
	}
	d.RoutineID, d.RoutineName = r.ID, r.Name
	id, err := enq.PostRoutineNotice(ctx, r.BotID, text, d)
	if err != nil || id == "" {
		s.log.Warn("routines: post notice", "routine", r.ID, "err", err)
		return nil
	}
	return &id
}

// grouped writes a count for people: "1,284". No count here passes maxMissedCount.
func grouped(n int) string {
	if n < 1000 {
		return strconv.Itoa(n)
	}
	return fmt.Sprintf("%d,%03d", n/1000, n%1000)
}

// --- missed runs ---

// missedRuns counts the times of a schedule from due up to until.
func missedRuns(sc domain.Schedule, due, until time.Time) (n int, last time.Time) {
	last = due
	for n = 1; n < maxMissedCount; n++ {
		next := Next(sc, last, &last)
		if next == nil || next.After(until) {
			break
		}
		last = *next
	}
	return n, last
}

// missedBefore keeps the note about missed runs on the late run that
// stands for them; any other run clears it.
func missedBefore(r domain.Routine, run domain.RoutineRun) *domain.MissedRuns {
	if run.Missed > 0 {
		return r.MissedRuns
	}
	return nil
}

// catchUp deals with what was due while the server was off, by the
// routine's choice (run once, skip, tell), and with an end date that has
// passed. It returns true when the stored routine changed. Callers hold trigMu.
func (s *Service) catchUp(ctx context.Context, r domain.Routine, ts []domain.Trigger, now time.Time) bool {
	ended := r.EndsAt != nil && !r.EndsAt.After(now)
	until := now
	if ended {
		until = *r.EndsAt
	}
	var late []domain.Trigger
	var newest *domain.Trigger
	total := 0
	var first, last time.Time
	for _, t := range ts {
		if t.Type != domain.TriggerSchedule || t.Paused || t.Schedule == nil || t.State.NextRunAt == nil {
			continue
		}
		due := *t.State.NextRunAt
		if now.Sub(due) < MissedGrace || due.After(until) {
			continue
		}
		n, end := missedRuns(*t.Schedule, due, until)
		total += n
		late = append(late, t)
		if first.IsZero() || due.Before(first) {
			first = due
		}
		if end.After(last) {
			last = end
			newest = &late[len(late)-1]
		}
	}
	if len(late) == 0 && !ended {
		return false
	}
	var run domain.RoutineRun
	var by domain.Trigger
	if len(late) > 0 {
		by = *newest
		run = domain.RoutineRun{Trigger: domain.TriggerSchedule, ScheduledFor: last}
		if !ended && (r.Missed == "" || r.Missed == domain.MissedRunOnce) && !s.waitingRun(ctx, r.ID) {
			for _, t := range late {
				if t.ID != by.ID {
					s.moveOn(ctx, t, now)
				}
			}
			run.Missed = total - 1
			detail := "Ran late, because the server was off."
			if run.Missed > 0 {
				detail = fmt.Sprintf("Ran late, because the server was off. It stands for %s missed runs.", grouped(total))
				r.MissedRuns = &domain.MissedRuns{Count: run.Missed, First: first, Last: last}
			}
			run.Detail = &detail
			if _, err := s.fire(ctx, r, &by, run); err != nil {
				s.log.Error("routines: late run", "routine", r.ID, "err", err)
			}
			return true
		}
		for _, t := range late {
			s.moveOn(ctx, t, now)
		}
		run.Missed = total
		s.skip(ctx, r, &by, run, missedReason(total))
		if m := r.MissedRuns; m != nil {
			total += m.Count
			if m.First.Before(first) {
				first = m.First
			}
		}
		missed := &domain.MissedRuns{Count: total, First: first, Last: last}
		if r.MissedRuns != nil {
			missed.ItemID = r.MissedRuns.ItemID
		}
		r.MissedRuns = missed
	}
	if list, err := s.store.RoutineTriggers(ctx, r.ID); err == nil {
		r.NextRunAt = nextOf(r, list)
		if len(late) > 0 && r.NextRunAt == nil && onlyOnce(list) {
			r.Enabled = false // a one-time run that will not come again
		}
	}
	if ended {
		r.Enabled, r.NextRunAt, r.EndedAt, r.EndedReason = false, nil, &now, domain.EndedDate
	}
	r.UpdatedAt = now
	if err := s.store.UpdateRoutine(ctx, r); err != nil {
		s.log.Error("routines: missed runs", "routine", r.ID, "err", err)
		return true
	}
	if len(late) > 0 && r.Missed == domain.MissedTell {
		text := fmt.Sprintf("%s did not run on %s, because the server was off.", r.Name, s.clock(ctx, last))
		if run.Missed > 1 {
			text = fmt.Sprintf("%s missed %s runs, the last one on %s, because the server was off.", r.Name, grouped(run.Missed), s.clock(ctx, last))
		}
		item := s.postNotice(ctx, r, text, domain.RoutineNoticeData{Event: domain.NoticeMissed, Count: run.Missed})
		if item != nil && r.MissedRuns != nil {
			r.MissedRuns.ItemID = item
			if err := s.store.UpdateRoutine(ctx, r); err != nil {
				s.log.Warn("routines: missed card", "routine", r.ID, "err", err)
			}
		}
		if s.notify != nil {
			_, _ = s.notify.Notify(ctx, r.BotID, r.Name+" was missed", text+" You can run it now.", item)
		}
	}
	if ended {
		s.postEnd(ctx, r)
	}
	s.publish(ctx, r.ID)
	return true
}

func missedReason(n int) string {
	if n > 1 {
		return fmt.Sprintf("Missed %d runs: the server was off.", n)
	}
	return "Missed: the server was off."
}

func onlyOnce(ts []domain.Trigger) bool {
	for _, t := range ts {
		if t.Schedule == nil || t.Schedule.Type != domain.ScheduleOnce {
			return false
		}
	}
	return len(ts) > 0
}

// moveOn sets a schedule to its next time without a run.
func (s *Service) moveOn(ctx context.Context, t domain.Trigger, now time.Time) {
	t.State.NextRunAt = Next(*t.Schedule, now, &now)
	_ = s.store.UpdateTriggerState(ctx, t.ID, t.Paused, t.State, now)
}

// clock writes a time the way the user reads it ("Mon 2 Jan at 15:04").
func (s *Service) clock(ctx context.Context, t time.Time) string {
	return t.In(usertz.Location(ctx, s.store)).Format("Mon 2 Jan at 15:04")
}

// --- failures ---

// countFailure counts failed runs of a schedule in a row and pauses the
// schedule after MaxRunFailures. It returns true when it paused it now.
func (s *Service) countFailure(ctx context.Context, r *domain.Routine, run domain.RoutineRun, ok, cancelled bool, now time.Time) bool {
	if cancelled {
		return false
	}
	ts, err := s.store.RoutineTriggers(ctx, r.ID)
	if err != nil {
		return false
	}
	paused := false
	for i := range ts {
		t := &ts[i]
		if t.Type != domain.TriggerSchedule {
			continue
		}
		if ok {
			// It works again, also when it was run by hand.
			if t.State.Failures > 0 && !t.Paused {
				t.State.Failures, t.State.LastError = 0, nil
				_ = s.store.UpdateTriggerState(ctx, t.ID, t.Paused, t.State, now)
			}
			continue
		}
		if run.Trigger != domain.TriggerSchedule || domain.Deref(run.TriggerID) != t.ID || t.Paused {
			continue
		}
		msg := domain.Truncate(domain.Deref(run.Reason), 400)
		t.State.Failures++
		t.State.LastError = &msg
		if t.State.Failures >= MaxRunFailures && r.Enabled {
			reason := fmt.Sprintf("Paused after %d failed runs in a row. Last error: %s", t.State.Failures, msg)
			t.Paused, t.State.PausedReason = true, &reason
			paused = true
			text := fmt.Sprintf("%s was paused: %d runs in a row failed.", r.Name, t.State.Failures)
			item := s.postNotice(ctx, *r, text, domain.RoutineNoticeData{Event: domain.NoticePaused, TriggerID: &t.ID,
				Count: t.State.Failures, Reason: &msg})
			t.State.PausedItemID = item
			if s.notify != nil {
				_, _ = s.notify.Notify(ctx, r.BotID, r.Name+" is paused", reason, item)
			}
		}
		_ = s.store.UpdateTriggerState(ctx, t.ID, t.Paused, t.State, now)
	}
	r.NextRunAt = nextOf(*r, ts)
	return paused
}

// --- reports ---

// remember keeps what a run told the user, for the next runs.
func (s *Service) remember(ctx context.Context, r domain.Routine, run domain.RoutineRun, res RunResult, now time.Time) {
	if !r.Remembers() {
		return
	}
	text := strings.TrimSpace(res.FinalText)
	if strings.Contains(text, NothingToReport) {
		text = ""
	}
	if told := strings.TrimSpace(res.Told); told != "" {
		text = strings.TrimSpace(told + "\n" + text)
	}
	if text == "" {
		return
	}
	if err := s.store.AddRoutineReport(ctx, domain.RoutineReport{ID: domain.NewID(), RoutineID: r.ID, RunID: run.ID,
		Text: domain.Truncate(text, maxReport), CreatedAt: now}); err != nil {
		s.log.Warn("routines: remember report", "routine", r.ID, "err", err)
	}
}

// Reports lists what a routine reported, newest first.
func (s *Service) Reports(ctx context.Context, id string) ([]domain.RoutineReport, error) {
	if _, err := s.store.Routine(ctx, id); err != nil {
		return nil, err
	}
	return s.store.RoutineReports(ctx, id, 0)
}

// ForgetReports clears what a routine remembers; the next run may report
// anything again.
func (s *Service) ForgetReports(ctx context.Context, id string) error {
	if _, err := s.store.Routine(ctx, id); err != nil {
		return err
	}
	if err := s.store.ClearRoutineReports(ctx, id); err != nil {
		return err
	}
	s.publish(ctx, id)
	return nil
}

// stopRuns stops the runs of a routine that are queued or running.
func (s *Service) stopRuns(ctx context.Context, id string) {
	r, err := s.store.Routine(ctx, id)
	if err != nil {
		return
	}
	runs, err := s.store.RoutineRuns(ctx, id, 0)
	if err != nil {
		return
	}
	enq := s.enqueuer()
	for _, run := range runs {
		if run.Status == domain.RunRunning && enq != nil {
			enq.StopRoutineRun(ctx, r.BotID, run.ID)
		}
	}
}

// endLostRuns ends the runs a restart of the server cut off. A run beside
// the chat has no session to go on with, and nothing in the chat would show
// that it stopped, so the thread and a notification say it.
func (s *Service) endLostRuns(ctx context.Context) {
	const reason = "The server stopped before the run ended."
	at := s.now()
	lost, err := s.store.RunningRoutineRuns(ctx)
	if err != nil {
		s.log.Warn("routines: lost runs", "err", err)
	}
	enq := s.enqueuer()
	var waits []string
	if enq != nil {
		lost = slices.DeleteFunc(lost, func(run domain.RoutineRun) bool {
			ok := enq.RunRestored(run.ID)
			if ok {
				waits = append(waits, run.ID)
			}
			return ok
		})
	}
	_ = s.store.FailRunningRoutineRuns(ctx, at, reason, waits)
	for _, run := range lost {
		r, err := s.store.Routine(ctx, run.RoutineID)
		if err != nil || run.StartedAt.After(at) || !s.ranBeside(ctx, r, run) {
			continue
		}
		status := domain.RunError
		r.LastStatus, r.UpdatedAt = &status, s.now()
		_ = s.store.UpdateRoutine(ctx, r)
		text := fmt.Sprintf("%s did not finish, because the server stopped. Run it again if you need the result.", r.Name)
		if enq != nil {
			_ = enq.PostRoutineNote(ctx, r.BotID, "routine_lost", text)
		}
		if s.notify != nil {
			_, _ = s.notify.Notify(ctx, r.BotID, r.Name+" failed", text, run.ItemID)
		}
		s.publish(ctx, r.ID)
	}
}

// ranBeside tells whether a run had its own session. A run that was still
// waiting for its turn has no item yet; the option of its routine says it.
func (s *Service) ranBeside(ctx context.Context, r domain.Routine, run domain.RoutineRun) bool {
	if run.ItemID == nil {
		return r.Beside
	}
	it, err := s.store.Item(ctx, *run.ItemID)
	if err != nil {
		return r.Beside
	}
	var d domain.RoutineRunData
	_ = json.Unmarshal(it.Data, &d)
	return d.Beside
}
