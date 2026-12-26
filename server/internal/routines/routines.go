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
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"acorn/internal/appevents"
	"acorn/internal/deps"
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
	// RunLost says in the bot's thread that a stop of the server ended a run.
	RunLost(ctx context.Context, botID, runID, text string) error
	// PostRoutineNotice writes a card about a routine (missed runs, paused,
	// ended) in the bot's thread and returns its item id.
	PostRoutineNotice(ctx context.Context, botID, text string, d domain.RoutineNoticeData) (string, error)
	// CanRun is false for a brain that no installed agent has.
	CanRun(b domain.Brain) bool
}

// Deps are what the service works with. Log has a default.
type Deps struct {
	Store  *store.Store
	Bus    events.Publisher
	Notify *notify.Service
	Engine Enqueuer
	Env    WatchEnv
	Apps   EventSource
	// Sender looks at the sender of a new mail. account is the name of the
	// mailbox, c says which folder of it was read.
	Sender func(ctx context.Context, account string, c domain.EventConfig, e appevents.Event) string
	// PublicURL is the server address that webhook URLs start with.
	PublicURL string
	Log       *slog.Logger
}

// Service manages routines and runs the scheduler and the watches.
type Service struct {
	store     *store.Store
	bus       events.Publisher
	notify    *notify.Service
	enq       Enqueuer
	env       WatchEnv
	apps      EventSource
	sender    func(ctx context.Context, account string, c domain.EventConfig, e appevents.Event) string
	publicURL string
	log       *slog.Logger
	now       func() time.Time
	client    *http.Client

	// trigMu serialises changes of routines and trigger state (user edits,
	// the scheduler, watches, webhooks) and guards limits and seenHook.
	trigMu   sync.Mutex
	limits   map[string][]time.Time // routine id → recent webhook calls
	seenHook map[string]seenDelivery

	inMu     sync.Mutex
	inflight map[string]bool // ids of the triggers being checked
	checks   sync.WaitGroup  // the checks the scheduler started

	cardMu sync.Mutex // answers to suggested routines

	wake chan struct{}
	soon chan checkAsk
}

// New returns a service.
func New(d Deps) *Service {
	deps.Check("routines", d, "Log")
	if d.Log == nil {
		d.Log = slog.Default()
	}
	return &Service{store: d.Store, bus: d.Bus, notify: d.Notify, enq: d.Engine, env: d.Env, apps: d.Apps, sender: d.Sender,
		publicURL: strings.TrimRight(strings.TrimSpace(d.PublicURL), "/"), log: d.Log, now: func() time.Time { return time.Now().UTC() },
		client: &http.Client{Timeout: 30 * time.Second}, limits: map[string][]time.Time{},
		seenHook: map[string]seenDelivery{}, inflight: map[string]bool{}, wake: make(chan struct{}, 1), soon: make(chan checkAsk, 32)}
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
	if ts == nil {
		ts = []domain.Trigger{}
	}
	hideAfterEnd(*r, ts)
	r.Schedule, r.NextRunAt = primarySchedule(ts), nextOf(*r, ts)
	words := make([]string, len(ts))
	for i := range ts {
		t := &ts[i]
		t.HumanText = s.triggerText(ctx, *t)
		words[i] = t.HumanText
		switch {
		case t.Webhook != nil:
			t.Webhook.URL = s.webhookURL(t.ID)
		case t.Event != nil && sourceDef(t.Event.Source).Instant:
			t.Event.URL = strings.Replace(s.webhookURL(t.ID), WebhookPath, EventWebhookPath, 1)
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
	return s.publicURL + WebhookPath + id
}

// WebhookPath is the path prefix of webhook URLs.
const WebhookPath = "/hooks/routines/"

// EventWebhookPath is the same for the webhooks of apps.
const EventWebhookPath = "/hooks/events/"

// Get returns a routine.
func (s *Service) Get(ctx context.Context, id string) (domain.Routine, error) {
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
	if r, err := s.Get(ctx, id); err == nil {
		s.bus.Publish(events.TypeRoutineUpdated, r)
	}
}

// --- writing ---

// saveState writes the state of a trigger.
func (s *Service) saveState(ctx context.Context, t domain.Trigger) error {
	err := s.store.UpdateTriggerState(ctx, t.ID, t.Paused, t.State, s.now())
	if err != nil {
		s.log.Error("routines: save trigger", "trigger", t.ID, "err", err)
	}
	return err
}

func (s *Service) saveRoutine(ctx context.Context, r domain.Routine) error {
	r.UpdatedAt = s.now()
	err := s.store.UpdateRoutine(ctx, r)
	if err != nil {
		s.log.Error("routines: save routine", "routine", r.ID, "err", err)
	}
	return err
}

// tell sends the user a notification.
func (s *Service) tell(ctx context.Context, r domain.Routine, title, text string, itemID *string) {
	if _, err := s.notify.Notify(ctx, r.BotID, title, text, itemID); err != nil {
		s.log.Error("routines: notify", "routine", r.ID, "err", err)
	}
}

// maxName is the most characters of a routine's name.
const maxName = 120

func checkName(name string) error {
	if utf8.RuneCountInString(strings.TrimSpace(name)) > maxName {
		return invalid("the name is longer than %d characters", maxName)
	}
	return nil
}

// validate checks a routine to be made, fills its defaults and prepares its
// triggers.
func (s *Service) validate(ctx context.Context, in *domain.RoutineInput, now time.Time) ([]domain.Trigger, triggerChanges, error) {
	fail := func(err error) ([]domain.Trigger, triggerChanges, error) { return nil, triggerChanges{}, err }
	if strings.TrimSpace(in.Name) == "" || strings.TrimSpace(in.Prompt) == "" {
		return fail(invalid("a routine needs a name and a prompt"))
	}
	if err := checkName(in.Name); err != nil {
		return fail(err)
	}
	if in.Notify == "" {
		in.Notify = domain.NotifyOnFindings
	}
	if !validNotify(in.Notify) {
		return fail(invalid("notify must be always, on_findings or never"))
	}
	if err := s.checkOptions(&in.RoutineOptions, in.Enabled, true, now); err != nil {
		return fail(err)
	}
	return s.prepareTriggers(ctx, nil, in.Triggers, false, now)
}

// Check validates a routine without making it and says in words when it
// would run (for the suggestions of bots).
func (s *Service) Check(ctx context.Context, in domain.RoutineInput) (string, error) {
	ts, _, err := s.validate(ctx, &in, s.now())
	if err != nil {
		return "", err
	}
	words := make([]string, len(ts))
	for i, t := range ts {
		words[i] = s.triggerText(ctx, t)
	}
	return strings.Join(words, " · "), nil
}

// Create stores a new routine. It does not run (D15): schedules wait for
// their time, a watch first stores what it sees.
func (s *Service) Create(ctx context.Context, in domain.RoutineInput, createdBy domain.RoutineMaker) (domain.Routine, error) {
	if _, err := s.store.Bot(ctx, in.BotID); err != nil {
		return domain.Routine{}, invalid("unknown bot %q", in.BotID)
	}
	s.trigMu.Lock()
	defer s.trigMu.Unlock()
	now := s.now()
	ts, changes, err := s.validate(ctx, &in, now)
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
	out, err := s.Get(ctx, r.ID)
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
	list := slices.Clone(old)
	if p.Triggers != nil {
		list = *p.Triggers
	}
	now := s.now()
	ts, changes, err := s.prepareTriggers(ctx, old, list, r.Enabled && !wasOn, now)
	if err != nil {
		return r, err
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
	out, err := s.Get(ctx, id)
	if err != nil {
		return out, err
	}
	s.bus.Publish(events.TypeRoutineUpdated, out)
	s.poke()
	return out, nil
}

func primarySchedule(ts []domain.Trigger) domain.Schedule {
	for _, t := range ts {
		if t.Schedule != nil {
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
		if t.Schedule != nil && !t.Paused {
			next = earlier(next, t.State.NextRunAt)
		}
	}
	if next != nil && r.EndsAt != nil && next.After(*r.EndsAt) {
		return nil
	}
	return next
}

// earlier is the first of two times; nil is never.
func earlier(a, b *time.Time) *time.Time {
	if a == nil || b != nil && b.Before(*a) {
		return b
	}
	return a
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
	return s.fire(ctx, r, domain.RoutineRun{Trigger: domain.TriggerManual}, nil, effects{})
}

// effects is what a run changes besides its own trigger and its routine.
type effects struct {
	// seen is what the trigger remembers from this run on.
	seen *string
	// passed are other schedules whose missed runs this run stands for.
	passed []domain.Trigger
}

// fire writes a run down, with all it changes, and enqueues it. With a trigger
// it also records the firing in t. When it cannot be written, nothing
// has happened and the trigger is still due. Callers hold trigMu.
func (s *Service) fire(ctx context.Context, r domain.Routine, run domain.RoutineRun, t *domain.Trigger, e effects) (domain.RoutineRun, error) {
	if s.featureOff(ctx, r) {
		return run, &features.OffError{Feature: features.Routines}
	}
	ts, err := s.store.RoutineTriggers(ctx, r.ID)
	if err != nil {
		return run, err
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
	r.LastRunAt, r.UpdatedAt = &now, now
	r.MissedRuns = missedBefore(r, run)
	changed := e.passed
	if t != nil {
		run.TriggerID = &t.ID
		r.RunCount++
		t.State.LastFiredAt = &now
		if t.Schedule != nil {
			passOver(t, now)
		}
		changed = append(changed, *t)
		planNext(&r, ts, changed)
		endIfDone(&r, ts, now)
	} else {
		r.NextRunAt = nextOf(r, ts)
	}
	if err := s.store.SaveRoutineStep(ctx, run, r, changed, e.seen); err != nil {
		return run, err
	}
	s.bus.Publish(events.TypeRoutineRun, run)
	if err := s.enq.EnqueueRoutine(ctx, r, run); err != nil {
		s.finish(ctx, run.ID, RunResult{Reason: err.Error()})
		return run, err
	}
	s.publish(ctx, r.ID)
	return run, nil
}

// passOver sets a schedule to its next time after now.
func passOver(t *domain.Trigger, now time.Time) { t.State.NextRunAt = Next(*t.Schedule, now, &now) }

// planNext puts the changed triggers into the list of a routine and works out
// its next run. A routine that had only one-time runs is off after the last one.
func planNext(r *domain.Routine, ts, changed []domain.Trigger) {
	for i := range ts {
		for _, c := range changed {
			if c.ID == ts[i].ID {
				ts[i] = c
			}
		}
	}
	if over(ts) {
		r.Enabled = false
	}
	r.NextRunAt = nextOf(*r, ts)
}

// over is true when all that starts a routine are one-time runs that have had
// their time.
func over(ts []domain.Trigger) bool {
	for _, t := range ts {
		if t.Schedule == nil || t.Schedule.Type != domain.ScheduleOnce || t.State.NextRunAt != nil {
			return false
		}
	}
	return len(ts) > 0
}

// skipped is the record of a run that did not happen, and why.
func skipped(r domain.Routine, run domain.RoutineRun, triggerID, reason string, now time.Time) domain.RoutineRun {
	run.ID = domain.NewID()
	run.RoutineID, run.TriggerID = r.ID, &triggerID
	run.StartedAt, run.FinishedAt = now, &now
	run.Status, run.Reason = domain.RunSkipped, &reason
	if run.ScheduledFor.IsZero() {
		run.ScheduledFor = now
	}
	return run
}

// skip writes down a run that did not happen, and the next times of the
// schedules it was due for. The routine comes back as it is stored.
func (s *Service) skip(ctx context.Context, r domain.Routine, run domain.RoutineRun, passed []domain.Trigger) (domain.Routine, error) {
	ts, err := s.store.RoutineTriggers(ctx, r.ID)
	if err != nil {
		return r, err
	}
	planNext(&r, ts, passed)
	r.UpdatedAt = run.StartedAt
	if err := s.store.SaveRoutineStep(ctx, run, r, passed, nil); err != nil {
		return r, err
	}
	s.bus.Publish(events.TypeRoutineRun, run)
	s.publish(ctx, r.ID)
	return r, nil
}

// RunResult is how a run's turn ended.
type RunResult struct {
	OK bool
	// Cancelled: somebody stopped it; no failure notification goes out.
	Cancelled bool
	// Held: a spending limit stopped it. It is no fault of the routine, so it
	// does not count towards a pause.
	Held      bool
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
	if err := s.store.UpdateRoutineRun(ctx, run); err != nil {
		s.log.Error("routines: end run", "run", run.ID, "err", err)
		return // it still counts as running: nobody is told that it ended
	}
	s.bus.Publish(events.TypeRoutineRun, run)
	r, err := s.store.Routine(ctx, run.RoutineID)
	if err != nil {
		return
	}
	r.LastStatus = &run.Status
	paused := s.countFailure(ctx, &r, run, ok, res.Cancelled || res.Held)
	if ok {
		s.remember(ctx, r, run, res, now)
	}
	_ = s.saveRoutine(ctx, r)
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
	if send {
		title := r.Name
		if !ok {
			title = r.Name + " failed"
		}
		body := strings.ReplaceAll(text, NothingToReport, "Nothing to report.")
		if body == "" {
			body = "Finished."
		}
		s.tell(ctx, r, title, body, res.ItemID)
	}
}

// SetRunItem links a run to its routine_run item. The engine calls it from
// EnqueueRoutine, so trigMu is held.
func (s *Service) SetRunItem(ctx context.Context, runID, itemID string) {
	run, err := s.store.RoutineRun(ctx, runID)
	if err == nil {
		run.ItemID = &itemID
		err = s.store.UpdateRoutineRun(ctx, run)
	}
	if err != nil {
		s.log.Error("routines: link run to its item", "run", runID, "err", err)
		return
	}
	s.bus.Publish(events.TypeRoutineRun, run)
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
	if !s.enq.StopRoutineRun(ctx, r.BotID, runID) {
		// The bot does not know the run (it was lost); end it here.
		s.FinishRun(ctx, runID, RunResult{Cancelled: true})
	}
	return s.store.RoutineRun(ctx, runID)
}

// --- scheduler ---

// Run is the scheduler loop. It returns when ctx has ended and the checks it
// started are over. Runs from before started, the start of the server, end first.
func (s *Service) Run(ctx context.Context, started time.Time) {
	defer s.checks.Wait()
	s.endLostRuns(ctx, started)
	for {
		wait := s.tick(ctx)
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-s.wake:
			t.Stop()
		case c := <-s.soon:
			t.Stop()
			s.checks.Go(func() {
				if err := s.CheckNow(ctx, c.routine, c.trigger); err != nil {
					s.log.Warn("routines: check now", "routine", c.routine, "err", err)
				}
			})
		case <-t.C:
		}
	}
}

// maxSleep is how long the scheduler sleeps at most. It is also when a
// step that could not be written is tried again.
const maxSleep = time.Minute

// tick fires due schedules, starts due checks and returns how long to sleep.
func (s *Service) tick(ctx context.Context) time.Duration {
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
	var next *time.Time
	for _, r := range rs {
		if !r.Enabled || s.featureOff(ctx, r) {
			continue
		}
		at, err := s.tickRoutine(ctx, r, all[r.ID], now)
		if err != nil {
			s.log.Error("routines: scheduler", "routine", r.ID, "err", err)
		}
		next = earlier(next, at)
	}
	if next == nil {
		return maxSleep
	}
	return min(max(next.Sub(now), 10*time.Millisecond), maxSleep)
}

// tickRoutine does what is due for one routine and returns when the next
// thing is. After an error that is not known; the next tick tries again.
func (s *Service) tickRoutine(ctx context.Context, r domain.Routine, ts []domain.Trigger, now time.Time) (next *time.Time, err error) {
	caughtUp, err := s.catchUp(ctx, r, ts, now)
	if err != nil {
		return nil, err
	}
	if caughtUp {
		if ts, err = s.store.RoutineTriggers(ctx, r.ID); err != nil {
			return nil, err
		}
	}
	for _, t := range ts {
		// What came before may have changed the routine or been its last run.
		if r, err = s.store.Routine(ctx, r.ID); err != nil || !r.Enabled {
			return nil, err
		}
		if t.Paused {
			continue
		}
		at := t.State.NextRunAt
		switch {
		case t.Schedule != nil:
			if at == nil && t.Schedule.Type != domain.ScheduleOnce {
				// The time zones of the system could not be read when it was planned.
				passOver(&t, now)
				if at = t.State.NextRunAt; at != nil {
					err = s.saveState(ctx, t)
				}
			} else if at != nil && !at.After(now) {
				at, err = s.fireScheduled(ctx, r, t, now)
			}
			if err != nil {
				return nil, err
			}
		case t.Watch != nil:
			if at == nil || !at.After(now) {
				at = s.startCheck(ctx, r, t)
			}
		case t.Event != nil:
			at = s.tickEvents(ctx, r, t, now)
		}
		next = earlier(next, at)
	}
	return earlier(next, r.EndsAt), nil
}

// fireScheduled runs a due schedule, or records a skipped run when the
// last run of the routine is still waiting for the bot. It returns when the
// schedule is due next.
func (s *Service) fireScheduled(ctx context.Context, r domain.Routine, t domain.Trigger, now time.Time) (*time.Time, error) {
	run := domain.RoutineRun{Trigger: domain.TriggerSchedule, ScheduledFor: *t.State.NextRunAt}
	var err error
	if s.waitingRun(ctx, r.ID) {
		passOver(&t, now)
		run = skipped(r, run, t.ID, "The last run had not started yet: the bot was still busy.", now)
		_, err = s.skip(ctx, r, run, []domain.Trigger{t})
	} else {
		_, err = s.fire(ctx, r, run, &t, effects{})
	}
	return t.State.NextRunAt, err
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
