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

// checkOptions checks what a routine is to have. chosen says that its brain was
// picked now; an odd one from before may stay, so that the routine can still be
// paused or renamed.
func (s *Service) checkOptions(o *domain.RoutineOptions, enabled, chosen bool, now time.Time) error {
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
		if err := o.Brain.Check(); chosen && err != nil {
			return invalid("%v", err)
		}
		if !s.enq.CanRun(*o.Brain) {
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
	if err := s.checkOptions(&r.RoutineOptions, r.Enabled, p.Brain.Set, s.now()); err != nil {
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
		if t.Schedule == nil || t.Paused {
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
	d.RoutineID, d.RoutineName = r.ID, r.Name
	id, err := s.enq.PostRoutineNotice(ctx, r.BotID, text, d)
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

// missed is what the schedules of a routine did not run while the server was off.
type missed struct {
	count       int
	first, last time.Time
	// late are the schedules with missed runs, already at their next time.
	late []domain.Trigger
	// newest is the one whose last missed run is the latest of all.
	newest domain.Trigger
}

// findMissed looks for runs that were due up to until.
func findMissed(ts []domain.Trigger, now, until time.Time) (m missed) {
	for _, t := range ts {
		due := t.State.NextRunAt
		if t.Schedule == nil || t.Paused || due == nil || now.Sub(*due) < MissedGrace || due.After(until) {
			continue
		}
		n, last := missedRuns(*t.Schedule, *due, until)
		m.count += n
		if m.first.IsZero() || due.Before(m.first) {
			m.first = *due
		}
		if last.After(m.last) {
			m.last, m.newest = last, t
		}
		passOver(&t, now)
		m.late = append(m.late, t)
	}
	return m
}

// catchUp deals with what was due while the server was off, by the
// routine's choice (run once, skip, tell), and with an end date that has
// passed. It returns true when the stored routine changed. Callers hold trigMu.
func (s *Service) catchUp(ctx context.Context, r domain.Routine, ts []domain.Trigger, now time.Time) (bool, error) {
	ended := r.EndsAt != nil && !r.EndsAt.After(now)
	until := now
	if ended {
		until = *r.EndsAt
	}
	m := findMissed(ts, now, until)
	if m.count == 0 && !ended {
		return false, nil
	}
	var err error
	if m.count > 0 {
		if !ended && (r.Missed == "" || r.Missed == domain.MissedRunOnce) && !s.waitingRun(ctx, r.ID) {
			return true, s.runLate(ctx, r, m)
		}
		if r, err = s.skipMissed(ctx, r, m, now); err != nil {
			return true, err
		}
	}
	if ended {
		err = s.endByDate(ctx, r, now)
	}
	return true, err
}

// runLate starts one run that stands for all the missed ones.
func (s *Service) runLate(ctx context.Context, r domain.Routine, m missed) error {
	detail := "Ran late, because the server was off."
	if m.count > 1 {
		detail = fmt.Sprintf("Ran late, because the server was off. It stands for %s missed runs.", grouped(m.count))
		r.MissedRuns = &domain.MissedRuns{Count: m.count - 1, First: m.first, Last: m.last}
	}
	run := domain.RoutineRun{Trigger: domain.TriggerSchedule, ScheduledFor: m.last, Missed: m.count - 1, Detail: &detail}
	_, err := s.fire(ctx, r, run, &m.newest, effects{passed: m.late})
	return err
}

// skipMissed writes the missed runs down without a run, and tells the user when
// the routine wants that.
func (s *Service) skipMissed(ctx context.Context, r domain.Routine, m missed, now time.Time) (domain.Routine, error) {
	reason := "Missed: the server was off."
	if m.count > 1 {
		reason = fmt.Sprintf("Missed %d runs: the server was off.", m.count)
	}
	run := domain.RoutineRun{Trigger: domain.TriggerSchedule, ScheduledFor: m.last, Missed: m.count}
	sum := domain.MissedRuns{Count: m.count, First: m.first, Last: m.last}
	if before := r.MissedRuns; before != nil {
		sum.Count += before.Count
		sum.ItemID = before.ItemID
		if before.First.Before(sum.First) {
			sum.First = before.First
		}
	}
	r.MissedRuns = &sum
	r, err := s.skip(ctx, r, skipped(r, run, m.newest.ID, reason, now), m.late)
	if err != nil || r.Missed != domain.MissedTell {
		return r, err
	}
	text := fmt.Sprintf("%s did not run on %s, because the server was off.", r.Name, s.clock(ctx, m.last))
	if m.count > 1 {
		text = fmt.Sprintf("%s missed %s runs, the last one on %s, because the server was off.", r.Name, grouped(m.count), s.clock(ctx, m.last))
	}
	item := s.postNotice(ctx, r, text, domain.RoutineNoticeData{Event: domain.NoticeMissed, Count: m.count})
	if item != nil {
		sum.ItemID = item
		_ = s.saveRoutine(ctx, r)
		s.publish(ctx, r.ID)
	}
	s.tell(ctx, r, r.Name+" was missed", text+" You can run it now.", item)
	return r, nil
}

// endByDate switches a routine off whose end date has passed.
func (s *Service) endByDate(ctx context.Context, r domain.Routine, now time.Time) error {
	r.Enabled, r.NextRunAt, r.EndedAt, r.EndedReason = false, nil, &now, domain.EndedDate
	if err := s.saveRoutine(ctx, r); err != nil {
		return err
	}
	s.postEnd(ctx, r)
	s.publish(ctx, r.ID)
	return nil
}

// clock writes a time the way the user reads it ("Mon 2 Jan at 15:04").
func (s *Service) clock(ctx context.Context, t time.Time) string {
	return t.In(usertz.Location(ctx, s.store)).Format("Mon 2 Jan at 15:04")
}

// --- failures ---

// countFailure counts failed runs of a schedule in a row and pauses the
// schedule after MaxRunFailures. It returns true when it paused it now.
func (s *Service) countFailure(ctx context.Context, r *domain.Routine, run domain.RoutineRun, ok, cancelled bool) bool {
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
		if t.Schedule == nil {
			continue
		}
		if ok {
			// It works again, also when it was run by hand.
			if t.State.Failures > 0 && !t.Paused {
				t.State.Failures, t.State.LastError = 0, nil
				_ = s.saveState(ctx, *t)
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
			s.tell(ctx, *r, r.Name+" is paused", reason, item)
		}
		_ = s.saveState(ctx, *t)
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
	for _, run := range runs {
		if run.Status == domain.RunRunning {
			s.enq.StopRoutineRun(ctx, r.BotID, run.ID)
		}
	}
}

// endLostRuns ends the runs a restart of the server cut off: those that began
// before started. The channels follow the bus by then, so the notification
// reaches them too. A run beside the chat has no session to go on with, and
// nothing in the chat would show that it stopped, so the thread and a
// notification say it.
func (s *Service) endLostRuns(ctx context.Context, started time.Time) {
	const reason = "The server stopped before the run ended."
	lost, err := s.store.RunningRoutineRuns(ctx)
	if err != nil {
		s.log.Warn("routines: lost runs", "err", err)
	}
	var waits []string
	lost = slices.DeleteFunc(lost, func(run domain.RoutineRun) bool {
		ok := s.enq.RunRestored(run.ID)
		if ok {
			waits = append(waits, run.ID)
		}
		return ok
	})
	if err := s.store.FailRunningRoutineRuns(ctx, started, reason, waits); err != nil {
		s.log.Error("routines: end lost runs", "err", err)
		return
	}
	for _, run := range lost {
		r, err := s.store.Routine(ctx, run.RoutineID)
		if err != nil || run.StartedAt.After(started) || !s.ranBeside(ctx, r, run) {
			continue
		}
		status := domain.RunError
		r.LastStatus = &status
		_ = s.saveRoutine(ctx, r)
		text := fmt.Sprintf("%s did not finish, because the server stopped. Run it again if you need the result.", r.Name)
		_ = s.enq.RunLost(ctx, r.BotID, run.ID, text)
		s.tell(ctx, r, r.Name+" failed", text, run.ItemID)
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
