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

const NothingToReport = "NOTHING_TO_REPORT"

type Enqueuer interface {
	EnqueueRoutine(ctx context.Context, r domain.Routine, run domain.RoutineRun) error
	StopRoutineRun(ctx context.Context, botID, runID string) bool
	RunRestored(runID string) bool
	PostRoutineNote(ctx context.Context, botID, code, text string) error
	RunLost(ctx context.Context, botID, runID, text string) error
	PostRoutineNotice(ctx context.Context, botID, text string, d domain.RoutineNoticeData) (string, error)
	CanRun(b domain.Brain) bool
}

type Deps struct {
	Store     *store.Store
	Bus       events.Publisher
	Notify    *notify.Service
	Engine    Enqueuer
	Env       WatchEnv
	Apps      EventSource
	Sender    func(ctx context.Context, account string, c domain.EventConfig, e appevents.Event) string
	PublicURL string
	Log       *slog.Logger
}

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

	trigMu   sync.Mutex
	limits   map[string][]time.Time
	seenHook map[string]seenDelivery

	inMu     sync.Mutex
	inflight map[string]bool
	checks   sync.WaitGroup

	cardMu sync.Mutex

	wake chan struct{}
	soon chan checkAsk
}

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

var ErrInvalid = errors.New("invalid routine")

var ErrNotRunning = errors.New("the run is not running")

func invalid(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, a...))
}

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
		if t.Webhook != nil {
			t.Webhook.URL = s.webhookURL(t.ID)
		}
	}
	r.Triggers = ts
	r.HumanSchedule = strings.Join(words, " · ")
	if len(words) == 0 {
		r.HumanSchedule = "Only when run by hand"
	}
	r.Running = running
}

func (s *Service) webhookURL(id string) string {
	return s.publicURL + WebhookPath + id
}

const WebhookPath = "/hooks/routines/"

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

func (s *Service) tell(ctx context.Context, r domain.Routine, title, text string, itemID *string) {
	if _, err := s.notify.Notify(ctx, r.BotID, title, text, itemID); err != nil {
		s.log.Error("routines: notify", "routine", r.ID, "err", err)
	}
}

const maxName = 120

func checkName(name string) error {
	if utf8.RuneCountInString(strings.TrimSpace(name)) > maxName {
		return invalid("the name is longer than %d characters", maxName)
	}
	return nil
}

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

func (s *Service) Create(ctx context.Context, in domain.RoutineInput, createdBy domain.RoutineMaker) (domain.Routine, error) {
	return s.create(ctx, in, createdBy, "")
}

func (s *Service) CreateByBot(ctx context.Context, in domain.RoutineInput, makerBotID string) (domain.Routine, error) {
	return s.create(ctx, in, domain.CreatedByBot, makerBotID)
}

func (s *Service) create(ctx context.Context, in domain.RoutineInput, createdBy domain.RoutineMaker, makerBotID string) (domain.Routine, error) {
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
	r := domain.Routine{RoutineInput: in, ID: domain.NewID(), CreatedBy: createdBy, MakerBotID: makerBotID, CreatedAt: now, UpdatedAt: now}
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

func earlier(a, b *time.Time) *time.Time {
	if a == nil || b != nil && b.Before(*a) {
		return b
	}
	return a
}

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

func (s *Service) Runs(ctx context.Context, id string) ([]domain.RoutineRun, error) {
	if _, err := s.store.Routine(ctx, id); err != nil {
		return nil, err
	}
	return s.store.RoutineRuns(ctx, id, store.KeepRuns)
}

func (s *Service) RunNow(ctx context.Context, id string) (domain.RoutineRun, error) {
	s.trigMu.Lock()
	defer s.trigMu.Unlock()
	r, err := s.store.Routine(ctx, id)
	if err != nil {
		return domain.RoutineRun{}, err
	}
	return s.fireLocked(ctx, r, domain.RoutineRun{Trigger: domain.TriggerManual}, nil, effects{})
}

type effects struct {
	seen   *string
	passed []domain.Trigger
}

func (s *Service) fireLocked(ctx context.Context, r domain.Routine, run domain.RoutineRun, t *domain.Trigger, e effects) (domain.RoutineRun, error) {
	if s.featureOff(ctx) {
		return run, &features.OffError{Feature: features.Routines}
	}
	ts, err := s.store.RoutineTriggers(ctx, r.ID)
	if err != nil {
		return run, err
	}
	now := s.now()
	if run.ID == "" {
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
		s.finishLocked(ctx, run.ID, RunResult{Reason: err.Error()})
		return run, err
	}
	s.publish(ctx, r.ID)
	return run, nil
}

func passOver(t *domain.Trigger, now time.Time) { t.State.NextRunAt = Next(*t.Schedule, now, &now) }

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

func EndedByItself(r domain.Routine, ts []domain.Trigger) bool {
	return !r.Enabled && (r.EndedAt != nil || over(ts))
}

func over(ts []domain.Trigger) bool {
	for _, t := range ts {
		if t.Schedule == nil || t.Schedule.Type != domain.ScheduleOnce || t.State.NextRunAt != nil {
			return false
		}
	}
	return len(ts) > 0
}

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

func (s *Service) skipLocked(ctx context.Context, r domain.Routine, run domain.RoutineRun, passed []domain.Trigger) (domain.Routine, error) {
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

type RunResult struct {
	OK        bool
	Cancelled bool
	Held      bool
	FinalText string
	ItemID    *string
	Notified  bool
	Reason    string
	Told      string
}

func (s *Service) FinishRun(ctx context.Context, runID string, res RunResult) {
	s.trigMu.Lock()
	defer s.trigMu.Unlock()
	s.finishLocked(ctx, runID, res)
}

func (s *Service) finishLocked(ctx context.Context, runID string, res RunResult) {
	run, err := s.store.RoutineRun(ctx, runID)
	if err != nil {
		return
	}
	if run.Status != domain.RunRunning {
		return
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
		return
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
		return
	}

	if res.Cancelled {
		return
	}
	text := strings.TrimSpace(res.FinalText)
	if !ok {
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
		send = false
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

func (s *Service) SetRunItemLocked(ctx context.Context, runID, itemID string) {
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
		s.FinishRun(ctx, runID, RunResult{Cancelled: true})
	}
	return s.store.RoutineRun(ctx, runID)
}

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

const maxSleep = time.Minute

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
		if !r.Enabled || s.featureOff(ctx) {
			continue
		}
		at, err := s.tickRoutineLocked(ctx, r, all[r.ID], now)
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

func (s *Service) tickRoutineLocked(ctx context.Context, r domain.Routine, ts []domain.Trigger, now time.Time) (next *time.Time, err error) {
	caughtUp, err := s.catchUpLocked(ctx, r, ts, now)
	if err != nil {
		return nil, err
	}
	if caughtUp {
		if ts, err = s.store.RoutineTriggers(ctx, r.ID); err != nil {
			return nil, err
		}
	}
	for _, t := range ts {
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
				passOver(&t, now)
				if at = t.State.NextRunAt; at != nil {
					err = s.saveState(ctx, t)
				}
			} else if at != nil && !at.After(now) {
				at, err = s.fireScheduledLocked(ctx, r, t, now)
			}
			if err != nil {
				return nil, err
			}
		case t.Watch != nil:
			if at == nil || !at.After(now) {
				at = s.startCheckLocked(ctx, r, t)
			}
		case t.Event != nil:
			at = s.tickEventsLocked(ctx, r, t, now)
		}
		next = earlier(next, at)
	}
	return earlier(next, r.EndsAt), nil
}

func (s *Service) fireScheduledLocked(ctx context.Context, r domain.Routine, t domain.Trigger, now time.Time) (*time.Time, error) {
	run := domain.RoutineRun{Trigger: domain.TriggerSchedule, ScheduledFor: *t.State.NextRunAt}
	var err error
	if s.waitingRun(ctx, r.ID) {
		passOver(&t, now)
		run = skipped(r, run, t.ID, "The last run had not started yet: the bot was still busy.", now)
		_, err = s.skipLocked(ctx, r, run, []domain.Trigger{t})
	} else {
		_, err = s.fireLocked(ctx, r, run, &t, effects{})
	}
	return t.State.NextRunAt, err
}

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
