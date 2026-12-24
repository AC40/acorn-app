// Package routines runs prompts for bots when a trigger fires: a schedule,
// a webhook call or a watched source that changed. A firing is recorded as
// a run and handed to the engine as a routine input.
package routines

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"acorn/internal/appevents"
	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/features"
	"acorn/internal/notify"
	"acorn/internal/store"
)

// NothingToReport is the answer a routine run gives when it found nothing;
// with notify "on_findings" no notification is sent then.
const NothingToReport = "NOTHING_TO_REPORT"

// Enqueuer hands runs to the bots (implemented by the engine).
type Enqueuer interface {
	// EnqueueRoutine queues a run. run.Context, when set, follows the
	// routine's prompt.
	EnqueueRoutine(ctx context.Context, r domain.Routine, run domain.RoutineRun) error
	// StopRoutineRun cancels the turn of a run, or takes it out of the
	// queue. It returns false when the bot has no such run.
	StopRoutineRun(ctx context.Context, botID, runID string) bool
	// RunRestored is true for a run that waited for the bot when the server
	// stopped and waits again since it started.
	RunRestored(runID string) bool
	// PostRoutineNote writes a short info line in the bot's thread.
	PostRoutineNote(ctx context.Context, botID, code, text string) error
	// PostRoutineNotice writes a card about a routine (missed runs, paused,
	// ended) in the bot's thread and returns its item id.
	PostRoutineNotice(ctx context.Context, botID, text string, d domain.RoutineNoticeData) (string, error)
}

// Service manages routines and runs the scheduler and the watches.
type Service struct {
	store  *store.Store
	bus    events.Publisher
	notify *notify.Service
	log    *slog.Logger
	now    func() time.Time

	mu        sync.Mutex
	enq       Enqueuer
	env       WatchEnv
	apps      EventSource
	sender    func(ctx context.Context, account string, c domain.EventConfig, e appevents.Event) string
	publicURL string
	client    *http.Client

	// trigMu serialises changes of routines and trigger state (user edits,
	// the scheduler, watches, webhooks).
	trigMu sync.Mutex

	limMu    sync.Mutex
	limits   map[string][]time.Time // routine id → recent webhook calls
	seenHook map[string]seenDelivery

	inMu     sync.Mutex
	inflight map[string]bool // watch trigger ids being checked

	wake chan struct{}
}

// New returns a service. Call SetEnqueuer before Run.
func New(s *store.Store, bus events.Publisher, n *notify.Service, log *slog.Logger) *Service {
	if log == nil {
		log = slog.Default()
	}
	return &Service{store: s, bus: bus, notify: n, log: log, now: func() time.Time { return time.Now().UTC() },
		client: &http.Client{Timeout: 30 * time.Second}, limits: map[string][]time.Time{},
		seenHook: map[string]seenDelivery{}, inflight: map[string]bool{}, wake: make(chan struct{}, 1)}
}

// SetEnqueuer connects the engine.
func (s *Service) SetEnqueuer(e Enqueuer) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.enq = e
}

// SetWatchEnv connects what watches need to run commands, read bot files
// and call connection tools.
func (s *Service) SetWatchEnv(e WatchEnv) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.env = e
}

// SetPublicURL sets the server address that webhook URLs start with.
func (s *Service) SetPublicURL(u string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.publicURL = strings.TrimRight(strings.TrimSpace(u), "/")
}

// SetHTTPClient replaces the client that fetches watched pages (tests).
func (s *Service) SetHTTPClient(c *http.Client) { s.client = c }

// SetClock replaces the clock (tests).
func (s *Service) SetClock(now func() time.Time) { s.now = now }

func (s *Service) enqueuer() Enqueuer {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.enq
}

func (s *Service) watchEnv() WatchEnv {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.env
}

func (s *Service) poke() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func validNotify(n string) bool {
	return n == domain.NotifyAlways || n == domain.NotifyOnFindings || n == domain.NotifyNever
}

// ErrInvalid wraps validation errors.
var ErrInvalid = errors.New("invalid routine")

// ErrNotRunning is returned when a run to stop has already ended.
var ErrNotRunning = errors.New("the run is not running")

func invalid(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, a...))
}

// --- reading ---

// decorate fills the fields a client reads but the store does not keep.
func (s *Service) decorate(ctx context.Context, r *domain.Routine, ts []domain.Trigger, running bool) {
	if r.Notify == "" {
		r.Notify = domain.NotifyOnFindings
	}
	if ts == nil {
		ts = []domain.Trigger{}
	}
	r.Schedule = domain.Schedule{}
	r.NextRunAt = nil
	hideAfterEnd(*r, ts)
	var words []string
	for i := range ts {
		t := &ts[i]
		t.HumanText = s.triggerText(ctx, *t)
		words = append(words, t.HumanText)
		switch t.Type {
		case domain.TriggerSchedule:
			if r.Schedule.Type == "" && t.Schedule != nil {
				r.Schedule = *t.Schedule
			}
			if r.Enabled && !t.Paused && t.State.NextRunAt != nil && (r.NextRunAt == nil || t.State.NextRunAt.Before(*r.NextRunAt)) {
				r.NextRunAt = t.State.NextRunAt
			}
		case domain.TriggerWebhook:
			if t.Webhook == nil {
				t.Webhook = &domain.WebhookConfig{}
			}
			t.Webhook.URL = s.webhookURL(t.ID)
		case domain.TriggerEvent:
			if t.Event != nil && sourceDef(t.Event.Source).Instant {
				t.Event.URL = strings.Replace(s.webhookURL(t.ID), WebhookPath, EventWebhookPath, 1)
			}
		}
	}
	r.Triggers = ts
	r.HumanSchedule = strings.Join(words, " · ")
	if len(words) == 0 {
		r.HumanSchedule = "Only when run by hand"
	}
	r.Running = running
}

// webhookURL is where a webhook trigger is called.
func (s *Service) webhookURL(id string) string {
	s.mu.Lock()
	base := s.publicURL
	s.mu.Unlock()
	return base + WebhookPath + id
}

// WebhookPath is the path prefix of webhook URLs.
const WebhookPath = "/hooks/routines/"

// EventWebhookPath is the same for the webhooks of apps.
const EventWebhookPath = "/hooks/events/"

func (s *Service) load(ctx context.Context, id string) (domain.Routine, error) {
	r, err := s.store.Routine(ctx, id)
	if err != nil {
		return r, err
	}
	ts, err := s.store.RoutineTriggers(ctx, id)
	if err != nil {
		return r, err
	}
	running, _ := s.store.RunningRoutineIDs(ctx)
	s.decorate(ctx, &r, ts, running[id])
	if counts, err := s.store.RoutineReportCounts(ctx); err == nil {
		r.ReportCount = counts[id]
	}
	return r, nil
}

// Get returns a routine.
func (s *Service) Get(ctx context.Context, id string) (domain.Routine, error) {
	return s.load(ctx, id)
}

// List lists routines (of one bot when botID is set).
func (s *Service) List(ctx context.Context, botID string) ([]domain.Routine, error) {
	rs, err := s.store.Routines(ctx, botID)
	if err != nil {
		return rs, err
	}
	all, err := s.store.AllRoutineTriggers(ctx)
	if err != nil {
		return nil, err
	}
	running, _ := s.store.RunningRoutineIDs(ctx)
	counts, _ := s.store.RoutineReportCounts(ctx)
	for i := range rs {
		s.decorate(ctx, &rs[i], all[rs[i].ID], running[rs[i].ID])
		rs[i].ReportCount = counts[rs[i].ID]
	}
	return rs, nil
}

func (s *Service) publish(ctx context.Context, id string) {
	if r, err := s.load(ctx, id); err == nil {
		s.bus.Publish(events.TypeRoutineUpdated, r)
	}
}

// --- writing ---

// maxName is the most characters of a routine's name.
const maxName = 120

func checkName(name string) error {
	if utf8.RuneCountInString(strings.TrimSpace(name)) > maxName {
		return invalid("the name is longer than %d characters", maxName)
	}
	return nil
}

// Create stores a new routine. It does not run (D15): schedules wait for
// their time, a watch first stores what it sees.
func (s *Service) Create(ctx context.Context, in domain.RoutineInput, createdBy string) (domain.Routine, error) {
	if strings.TrimSpace(in.Name) == "" || strings.TrimSpace(in.Prompt) == "" {
		return domain.Routine{}, invalid("a routine needs a name and a prompt")
	}
	if err := checkName(in.Name); err != nil {
		return domain.Routine{}, err
	}
	if in.Notify == "" {
		in.Notify = domain.NotifyOnFindings
	}
	if !validNotify(in.Notify) {
		return domain.Routine{}, invalid("notify must be always, on_findings or never")
	}
	if _, err := s.store.Bot(ctx, in.BotID); err != nil {
		return domain.Routine{}, invalid("unknown bot %q", in.BotID)
	}
	list := in.Triggers
	if list == nil && in.Schedule.Type != "" {
		sc := in.Schedule
		list = []domain.Trigger{{Type: domain.TriggerSchedule, Schedule: &sc}}
	}
	s.trigMu.Lock()
	defer s.trigMu.Unlock()
	now := s.now()
	if err := s.checkOptions(&in.RoutineOptions, in.Enabled, now); err != nil {
		return domain.Routine{}, err
	}
	ts, changes, err := s.prepareTriggers(nil, list, now)
	if err != nil {
		return domain.Routine{}, err
	}
	r := domain.Routine{RoutineInput: in, ID: domain.NewID(), CreatedBy: createdBy, CreatedAt: now, UpdatedAt: now}
	r.Triggers = nil
	r.Schedule = primarySchedule(ts)
	r.NextRunAt = nextOf(r, ts)
	if err := s.store.CreateRoutine(ctx, r); err != nil {
		return r, err
	}
	if err := s.saveTriggers(ctx, r.ID, ts, changes, now); err != nil {
		return r, err
	}
	out, err := s.load(ctx, r.ID)
	if err != nil {
		return out, err
	}
	s.bus.Publish(events.TypeRoutineUpdated, out)
	s.poke()
	return out, nil
}

// Update applies a patch.
func (s *Service) Update(ctx context.Context, id string, p domain.RoutinePatch) (domain.Routine, error) {
	s.trigMu.Lock()
	defer s.trigMu.Unlock()
	r, err := s.store.Routine(ctx, id)
	if err != nil {
		return r, err
	}
	old, err := s.store.RoutineTriggers(ctx, id)
	if err != nil {
		return r, err
	}
	wasOn := r.Enabled
	if p.Name != nil {
		// A longer name from before may stay.
		if *p.Name != r.Name {
			if err := checkName(*p.Name); err != nil {
				return r, err
			}
		}
		r.Name = *p.Name
	}
	if p.Prompt != nil {
		r.Prompt = *p.Prompt
	}
	if p.Notify != nil {
		if !validNotify(*p.Notify) {
			return r, invalid("notify must be always, on_findings or never")
		}
		r.Notify = *p.Notify
	}
	if err := s.patchOptions(&r, p); err != nil {
		return r, err
	}
	if strings.TrimSpace(r.Name) == "" || strings.TrimSpace(r.Prompt) == "" {
		return r, invalid("a routine needs a name and a prompt")
	}
	list := cloneTriggers(old)
	switch {
	case p.Triggers != nil:
		list = *p.Triggers
	case p.Schedule != nil:
		sc := *p.Schedule
		replaced := false
		for i := range list {
			if list[i].Type == domain.TriggerSchedule {
				list[i].Schedule = &sc
				replaced = true
				break
			}
		}
		if !replaced {
			list = append(list, domain.Trigger{Type: domain.TriggerSchedule, Schedule: &sc})
		}
	}
	now := s.now()
	ts, changes, err := s.prepareTriggers(old, list, now)
	if err != nil {
		return r, err
	}
	if r.Enabled && !wasOn {
		// Turned on again: what happened meanwhile is the past.
		for i, t := range ts {
			if t.Type == domain.TriggerEvent {
				ts[i].State = domain.TriggerState{LastFiredAt: t.State.LastFiredAt, NextRunAt: &now}
				changes.resetBaselines = append(changes.resetBaselines, t.ID)
			}
		}
	}
	r.Schedule = primarySchedule(ts)
	r.NextRunAt = nextOf(r, ts)
	r.UpdatedAt = now
	if err := s.store.UpdateRoutine(ctx, r); err != nil {
		return r, err
	}
	if err := s.saveTriggers(ctx, r.ID, ts, changes, now); err != nil {
		return r, err
	}
	out, err := s.load(ctx, id)
	if err != nil {
		return out, err
	}
	s.bus.Publish(events.TypeRoutineUpdated, out)
	s.poke()
	return out, nil
}

func cloneTriggers(ts []domain.Trigger) []domain.Trigger {
	out := make([]domain.Trigger, len(ts))
	copy(out, ts)
	return out
}

func primarySchedule(ts []domain.Trigger) domain.Schedule {
	for _, t := range ts {
		if t.Type == domain.TriggerSchedule && t.Schedule != nil {
			return *t.Schedule
		}
	}
	return domain.Schedule{}
}

// nextOf is the routine's next scheduled run (nil when off, or when none
// comes before its end date).
func nextOf(r domain.Routine, ts []domain.Trigger) *time.Time {
	if !r.Enabled {
		return nil
	}
	var next *time.Time
	for _, t := range ts {
		if t.Type == domain.TriggerSchedule && !t.Paused && t.State.NextRunAt != nil && (next == nil || t.State.NextRunAt.Before(*next)) {
			next = t.State.NextRunAt
		}
	}
	if next != nil && r.EndsAt != nil && next.After(*r.EndsAt) {
		return nil
	}
	return next
}

// Delete removes a routine and stops a run that is still going. It can come
// back with Restore.
func (s *Service) Delete(ctx context.Context, id string) error {
	s.stopRuns(ctx, id)
	s.trigMu.Lock()
	defer s.trigMu.Unlock()
	if err := s.store.DeleteRoutine(ctx, id); err != nil {
		return err
	}
	s.bus.Publish(events.TypeRoutineDeleted, map[string]string{"id": id})
	s.poke()
	return nil
}

// --- runs ---

// Runs returns the run history, newest first.
func (s *Service) Runs(ctx context.Context, id string) ([]domain.RoutineRun, error) {
	if _, err := s.store.Routine(ctx, id); err != nil {
		return nil, err
	}
	return s.store.RoutineRuns(ctx, id, store.KeepRuns)
}

// RunNow fires a routine immediately (enabled or not).
func (s *Service) RunNow(ctx context.Context, id string) (domain.RoutineRun, error) {
	s.trigMu.Lock()
	defer s.trigMu.Unlock()
	r, err := s.store.Routine(ctx, id)
	if err != nil {
		return domain.RoutineRun{}, err
	}
	now := s.now()
	return s.fire(ctx, r, nil, domain.RoutineRun{Trigger: domain.TriggerManual, ScheduledFor: now})
}

// fire records a run and enqueues it. With a trigger it also records the
// firing in the trigger's state. Callers hold trigMu.
func (s *Service) fire(ctx context.Context, r domain.Routine, t *domain.Trigger, run domain.RoutineRun) (domain.RoutineRun, error) {
	enq := s.enqueuer()
	if enq == nil {
		return domain.RoutineRun{}, errors.New("routines: engine not connected")
	}
	if s.featureOff(ctx, r) {
		return domain.RoutineRun{}, &features.OffError{Feature: features.Routines}
	}
	now := s.now()
	if run.ID == "" { // RetryRun knows it before
		run.ID = domain.NewID()
	}
	run.RoutineID = r.ID
	run.StartedAt = now
	run.Status = domain.RunRunning
	if run.ScheduledFor.IsZero() {
		run.ScheduledFor = now
	}
	if t != nil {
		run.TriggerID = &t.ID
	}
	if err := s.store.CreateRoutineRun(ctx, run); err != nil {
		return run, err
	}
	r.LastRunAt = &now
	r.MissedRuns = missedBefore(r, run)
	if t != nil {
		r.RunCount++
		t.State.LastFiredAt = &now
		if t.Type == domain.TriggerSchedule && t.Schedule != nil {
			t.State.NextRunAt = Next(*t.Schedule, now, &now)
		}
		_ = s.store.UpdateTriggerState(ctx, t.ID, t.Paused, t.State, now)
		if t.Type == domain.TriggerSchedule && t.Schedule != nil && t.Schedule.Type == domain.ScheduleOnce {
			// A routine whose only trigger was a one-time schedule is done.
			if ts, err := s.store.RoutineTriggers(ctx, r.ID); err == nil && len(ts) == 1 {
				r.Enabled = false
			}
		}
	}
	if ts, err := s.store.RoutineTriggers(ctx, r.ID); err == nil {
		r.NextRunAt = nextOf(r, ts)
		if t != nil {
			endIfDone(&r, ts, now)
		}
	}
	r.UpdatedAt = now
	if err := s.store.UpdateRoutine(ctx, r); err != nil {
		return run, err
	}
	s.bus.Publish(events.TypeRoutineRun, run)
	if err := enq.EnqueueRoutine(ctx, r, run); err != nil {
		s.finish(ctx, run.ID, RunResult{Reason: err.Error()})
		return run, err
	}
	s.publish(ctx, r.ID)
	return run, nil
}

// skip records a run that did not happen and why.
func (s *Service) skip(ctx context.Context, r domain.Routine, t *domain.Trigger, run domain.RoutineRun, reason string) domain.RoutineRun {
	now := s.now()
	run.ID = domain.NewID()
	run.RoutineID = r.ID
	run.StartedAt = now
	run.FinishedAt = &now
	run.Status = domain.RunSkipped
	run.Reason = &reason
	if run.ScheduledFor.IsZero() {
		run.ScheduledFor = now
	}
	if t != nil {
		run.TriggerID = &t.ID
	}
	if err := s.store.CreateRoutineRun(ctx, run); err != nil {
		s.log.Error("routines: record skipped run", "routine", r.ID, "err", err)
		return run
	}
	s.bus.Publish(events.TypeRoutineRun, run)
	return run
}

// RunResult is how a run's turn ended.
type RunResult struct {
	OK bool
	// Cancelled: somebody stopped it; no failure notification goes out.
	Cancelled bool
	FinalText string
	ItemID    *string
	// Notified says that the bot already sent the user a notification
	// itself in this run (notify_user), so no second one goes out.
	Notified bool
	// Reason says why it failed.
	Reason string
	// Told is what the bot told the user with notify_user in this run.
	Told string
}

// FinishRun is called by the engine when the run's turn ended.
func (s *Service) FinishRun(ctx context.Context, runID string, res RunResult) {
	s.trigMu.Lock()
	defer s.trigMu.Unlock()
	s.finish(ctx, runID, res)
}

// finish ends a run. Callers hold trigMu.
func (s *Service) finish(ctx context.Context, runID string, res RunResult) {
	run, err := s.store.RoutineRun(ctx, runID)
	if err != nil {
		return
	}
	if run.Status != domain.RunRunning {
		return // already ended (stopped)
	}
	now := s.now()
	run.FinishedAt = &now
	run.Status = domain.RunOK
	ok := res.OK && !res.Cancelled
	if !ok {
		run.Status = domain.RunError
		reason := strings.TrimSpace(res.Reason)
		if res.Cancelled && reason == "" {
			reason = "Stopped."
		}
		if reason == "" {
			reason = "The run failed."
		}
		run.Reason = &reason
	}
	if res.ItemID != nil && run.ItemID == nil {
		run.ItemID = res.ItemID
	}
	_ = s.store.UpdateRoutineRun(ctx, run)
	s.bus.Publish(events.TypeRoutineRun, run)
	r, err := s.store.Routine(ctx, run.RoutineID)
	if err != nil {
		return
	}
	r.LastStatus = &run.Status
	r.UpdatedAt = now
	paused := s.countFailure(ctx, &r, run, ok, res.Cancelled, now)
	if ok {
		s.remember(ctx, r, run, res, now)
	}
	_ = s.store.UpdateRoutine(ctx, r)
	s.publish(ctx, r.ID)
	s.noteEnd(ctx, r, run)
	if paused {
		return // the notice about the pause says that the run failed
	}

	if res.Cancelled {
		return
	}
	text := strings.TrimSpace(res.FinalText)
	if !ok && text == "" {
		text = domain.Deref(run.Reason)
	}
	send := false
	switch r.Notify {
	case domain.NotifyAlways:
		send = true
	case domain.NotifyOnFindings:
		send = !ok || (text != "" && !strings.Contains(text, NothingToReport))
	}
	if res.Notified && ok {
		send = false // the bot told the user itself (notify_user); once is enough
	}
	if send && s.notify != nil {
		title := r.Name
		if !ok {
			title = r.Name + " failed"
		}
		body := strings.ReplaceAll(text, NothingToReport, "Nothing to report.")
		if body == "" {
			body = "Finished."
		}
		_, _ = s.notify.Notify(ctx, r.BotID, title, body, res.ItemID)
	}
}

// SetRunItem links a run to its routine_run item.
func (s *Service) SetRunItem(ctx context.Context, runID, itemID string) {
	if run, err := s.store.RoutineRun(ctx, runID); err == nil {
		run.ItemID = &itemID
		_ = s.store.UpdateRoutineRun(ctx, run)
		s.bus.Publish(events.TypeRoutineRun, run)
	}
}

// StopRun stops a running run: it cancels the bot's turn for it, or takes
// it out of the bot's queue.
func (s *Service) StopRun(ctx context.Context, routineID, runID string) (domain.RoutineRun, error) {
	run, err := s.store.RoutineRun(ctx, runID)
	if err != nil || run.RoutineID != routineID {
		return run, store.ErrNotFound
	}
	if run.Status != domain.RunRunning {
		return run, ErrNotRunning
	}
	r, err := s.store.Routine(ctx, routineID)
	if err != nil {
		return run, err
	}
	stopped := false
	if enq := s.enqueuer(); enq != nil {
		stopped = enq.StopRoutineRun(ctx, r.BotID, runID)
	}
	if !stopped {
		// The bot does not know the run (it was lost); end it here.
		s.FinishRun(ctx, runID, RunResult{Cancelled: true})
	}
	return s.store.RoutineRun(ctx, runID)
}

// --- scheduler ---

// Run is the scheduler loop. It returns when ctx ends.
func (s *Service) Run(ctx context.Context) {
	s.endLostRuns(ctx)
	for {
		wait := s.tick(ctx)
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-s.wake:
			t.Stop()
		case <-t.C:
		}
	}
}

// tick fires due schedules, starts due watch checks and returns how long
// to sleep.
func (s *Service) tick(ctx context.Context) time.Duration {
	const maxSleep = time.Minute
	s.trigMu.Lock()
	defer s.trigMu.Unlock()
	rs, err := s.store.Routines(ctx, "")
	if err != nil {
		s.log.Error("routines: list", "err", err)
		return maxSleep
	}
	all, err := s.store.AllRoutineTriggers(ctx)
	if err != nil {
		s.log.Error("routines: triggers", "err", err)
		return maxSleep
	}
	now := s.now()
	sleep := maxSleep
	wait := func(at *time.Time) {
		if at != nil {
			if d := at.Sub(now); d < sleep {
				sleep = d
			}
		}
	}
	for _, r := range rs {
		if !r.Enabled || s.featureOff(ctx, r) {
			continue
		}
		triggers := all[r.ID]
		if s.catchUp(ctx, r, triggers, now) {
			// Runs were missed, or the routine came to its end: read it again.
			if r, err = s.store.Routine(ctx, r.ID); err != nil || !r.Enabled {
				continue
			}
			if triggers, err = s.store.RoutineTriggers(ctx, r.ID); err != nil {
				continue
			}
		}
		wait(r.EndsAt)
		for _, t := range triggers {
			if t.Paused || !r.Enabled { // off after its last run
				continue
			}
			switch t.Type {
			case domain.TriggerSchedule:
				if t.Schedule == nil {
					continue
				}
				if t.State.NextRunAt == nil {
					// Newly enabled or after a restart: compute without firing.
					t.State.NextRunAt = Next(*t.Schedule, now, t.State.LastFiredAt)
					if t.Schedule.Type == domain.ScheduleOnce && t.Schedule.At != nil && !t.Schedule.At.After(now) && t.State.LastFiredAt == nil {
						t.State.NextRunAt = t.Schedule.At // a missed one-time run still runs
					}
					if t.State.NextRunAt == nil {
						continue
					}
					_ = s.store.UpdateTriggerState(ctx, t.ID, t.Paused, t.State, now)
				}
				if !t.State.NextRunAt.After(now) {
					s.fireScheduled(ctx, r, t)
					// fire moved the routine row on; read it again for the next trigger.
					if fresh, err := s.store.Routine(ctx, r.ID); err == nil {
						r = fresh
					}
					wait(t.State.NextRunAt)
					continue
				}
				wait(t.State.NextRunAt)
			case domain.TriggerWatch:
				if t.Watch == nil {
					continue
				}
				if t.State.NextRunAt == nil || !t.State.NextRunAt.After(now) {
					if s.startCheck(ctx, r, t) {
						next := now.Add(watchEvery(*t.Watch))
						wait(&next)
					}
					continue
				}
				wait(t.State.NextRunAt)
			case domain.TriggerEvent:
				if t.Event == nil {
					continue
				}
				wait(s.tickEvents(ctx, r, t, now))
				if fresh, err := s.store.Routine(ctx, r.ID); err == nil {
					r = fresh // a run may have moved it on
				}
			}
		}
	}
	if sleep < 10*time.Millisecond {
		sleep = 10 * time.Millisecond
	}
	return sleep
}

// fireScheduled runs a due schedule, or records a skipped run when the
// last run of the routine is still waiting for the bot.
func (s *Service) fireScheduled(ctx context.Context, r domain.Routine, t domain.Trigger) {
	due := *t.State.NextRunAt
	run := domain.RoutineRun{Trigger: domain.TriggerSchedule, ScheduledFor: due}
	if s.waitingRun(ctx, r.ID) {
		now := s.now()
		t.State.NextRunAt = Next(*t.Schedule, now, &now)
		_ = s.store.UpdateTriggerState(ctx, t.ID, t.Paused, t.State, now)
		s.skip(ctx, r, &t, run, "The last run had not started yet: the bot was still busy.")
		if ts, err := s.store.RoutineTriggers(ctx, r.ID); err == nil {
			r.NextRunAt = nextOf(r, ts)
			r.UpdatedAt = now
			_ = s.store.UpdateRoutine(ctx, r)
		}
		s.publish(ctx, r.ID)
		return
	}
	if _, err := s.fire(ctx, r, &t, run); err != nil {
		s.log.Error("routines: fire", "routine", r.ID, "err", err)
	}
}

// waitingRun reports whether a run of the routine is queued and has not
// started yet.
func (s *Service) waitingRun(ctx context.Context, routineID string) bool {
	runs, err := s.store.RoutineRuns(ctx, routineID, 5)
	if err != nil {
		return false
	}
	for _, run := range runs {
		if run.Status != domain.RunRunning || run.ItemID == nil {
			continue
		}
		if it, err := s.store.Item(ctx, *run.ItemID); err == nil && it.Status == domain.ItemQueued {
			return true
		}
	}
	return false
}
