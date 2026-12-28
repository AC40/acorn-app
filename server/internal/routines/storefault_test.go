package routines

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"acorn/internal/domain"
)

func (f *fixture) refuse(t *testing.T, write string) func() {
	t.Helper()
	_, err := f.st.DB().Exec(`CREATE TRIGGER refuse BEFORE ` + write + ` BEGIN SELECT RAISE(ABORT, 'the disk is full'); END`)
	f.must(t, err)
	return func() {
		_, err := f.st.DB().Exec(`DROP TRIGGER refuse`)
		f.must(t, err)
	}
}

func TestTheSchedulerWaitsWhenARunCannotBeWritten(t *testing.T) {
	t.Parallel()
	f, ctx := newFixture(t), context.Background()
	f.with(t, domain.RoutineOptions{})
	f.advance(time.Hour + time.Second)
	for _, write := range []string{"INSERT ON routine_runs", "UPDATE OF state ON routine_triggers"} {
		again := f.refuse(t, write)
		if d := f.svc.tick(ctx); d < 30*time.Second {
			t.Errorf("%s: it tries again after %v", write, d)
		}
		if f.enq.count() != 0 {
			t.Errorf("%s: a run started that is not written down", write)
		}
		again()
	}
	f.svc.tick(ctx)
	if d := f.svc.tick(ctx); f.enq.count() != 1 || d < 30*time.Second {
		t.Fatalf("%d runs, sleep %v", f.enq.count(), d)
	}
}

func TestAScheduleGoesOnWhenItsTimeZoneIsBack(t *testing.T) {
	t.Parallel()
	f, ctx := newFixture(t), context.Background()
	zone := func(id, tz string) {
		t.Helper()
		_, err := f.st.DB().Exec(`UPDATE routine_triggers SET config = json_set(config, '$.schedule.timezone', ?) WHERE id = ?`, tz, id)
		f.must(t, err)
	}
	r := f.with(t, domain.RoutineOptions{}, domain.Trigger{Type: domain.TriggerSchedule,
		Schedule: &domain.Schedule{Type: domain.ScheduleCron, Cron: "0 * * * *", Timezone: "Europe/Berlin"}})
	id := r.Triggers[0].ID
	zone(id, "Europe/Gone")
	f.advance(time.Hour)
	f.svc.tick(ctx)
	if f.get(t, r.ID).NextRunAt != nil || f.enq.count() != 1 {
		t.Fatalf("%d runs, next %v", f.enq.count(), f.get(t, r.ID).NextRunAt)
	}
	zone(id, "Europe/Berlin")
	f.svc.tick(ctx)
	f.advance(time.Hour)
	f.svc.tick(ctx)
	if f.enq.count() != 2 {
		t.Fatalf("%d runs", f.enq.count())
	}
}

func TestAfterARunTheSchedulerSleeps(t *testing.T) {
	t.Parallel()
	f, ctx := newFixture(t), context.Background()
	f.with(t, domain.RoutineOptions{})
	f.advance(time.Hour + time.Second)
	if d := f.svc.tick(ctx); f.enq.count() != 1 || d != time.Minute {
		t.Fatalf("%d runs, sleep %v", f.enq.count(), d)
	}
}

func TestARunThatCannotBeEndedIsNotCalledFinished(t *testing.T) {
	t.Parallel()
	f, ctx := newFixture(t), context.Background()
	r := f.with(t, domain.RoutineOptions{})
	run, err := f.svc.RunNow(ctx, r.ID)
	f.must(t, err)
	f.refuse(t, "UPDATE ON routine_runs")
	f.svc.FinishRun(ctx, run.ID, RunResult{OK: true, FinalText: "done"})
	if n := f.notes(t); len(n) != 0 {
		t.Fatalf("the user is told %q, and the run is still running", n[0].Title)
	}
}

func TestAnUnreadableEventMemoryStays(t *testing.T) {
	t.Parallel()
	w, ctx := newWorld(t), context.Background()
	r := w.create(t, onIssues())
	id := w.check(t, r).ID
	const broken = `{"waiting":[{"title":"Cra`
	w.must(t, w.st.SetTriggerBaseline(ctx, id, broken))
	w.advance(time.Minute)
	at := w.clock
	w.answer(func(string) (int, string) { return 200, issues(at, 1) })
	tr := w.check(t, r)
	if !strings.Contains(domain.Deref(tr.State.LastError), "damaged") {
		t.Errorf("the trigger does not say what is wrong: %+v", tr.State)
	}
	tr.State.GroupUntil = &at
	w.must(t, w.st.UpdateTriggerState(ctx, id, false, tr.State, at))
	if d := w.svc.tick(ctx); d < 10*time.Second {
		t.Errorf("the scheduler comes back after %v", d)
	}
	w.svc.checks.Wait()
	if b, err := w.st.TriggerBaseline(ctx, id); err != nil || b != broken {
		t.Fatalf("the memory was replaced by %q %v", b, err)
	}
}

func TestAWatchDoesNotForgetAChange(t *testing.T) {
	t.Parallel()
	f, ctx := newFixture(t), context.Background()
	f.env.set("one", nil)
	r := f.create(t, watchTrigger(domain.WatchSource{Kind: domain.WatchCommand, Command: "x"}))
	id := r.Triggers[0].ID
	f.must(t, f.svc.CheckNow(ctx, r.ID, id))
	f.env.set("two", nil)
	again := f.refuse(t, "INSERT ON routine_runs")
	_ = f.svc.CheckNow(ctx, r.ID, id)
	again()
	f.must(t, f.svc.CheckNow(ctx, r.ID, id))
	if f.enq.count() != 1 || !strings.Contains(f.enq.last().Context, "+ two") {
		t.Fatalf("%d runs", f.enq.count())
	}
	f.must(t, f.svc.CheckNow(ctx, r.ID, id))
	if f.enq.count() != 1 {
		t.Fatal("one change, two runs")
	}
}

func TestAChangeSeenWhileTheRoutineIsOffIsNewsLater(t *testing.T) {
	t.Parallel()
	f, ctx := newFixture(t), context.Background()
	f.env.set("one", nil)
	r := f.create(t, watchTrigger(domain.WatchSource{Kind: domain.WatchCommand, Command: "x"}))
	id := r.Triggers[0].ID
	f.must(t, f.svc.CheckNow(ctx, r.ID, id))
	f.enable(t, r.ID, false)
	f.env.set("two", nil)
	f.must(t, f.svc.CheckNow(ctx, r.ID, id))
	if f.enq.count() != 0 {
		t.Fatal("a routine that is off ran")
	}
	f.enable(t, r.ID, true)
	f.must(t, f.svc.CheckNow(ctx, r.ID, id))
	if f.enq.count() != 1 {
		t.Fatalf("%d runs", f.enq.count())
	}
}

func TestARetryWithoutItsCauseIsRefused(t *testing.T) {
	t.Parallel()
	f, ctx := newFixture(t), context.Background()
	r := f.with(t, domain.RoutineOptions{}, domain.Trigger{Type: domain.TriggerWebhook})
	item := func(data string) string {
		it := domain.Item{ID: domain.NewID(), ThreadID: f.bot.ThreadID, Kind: domain.KindRoutineRun, Status: domain.ItemError,
			Author: domain.Author{Type: "routine"}, Data: json.RawMessage(data), CreatedAt: domain.Now(), UpdatedAt: domain.Now()}
		f.must(t, f.st.CreateItem(ctx, &it))
		return it.ID
	}
	for name, c := range map[string]struct {
		item string
		ok   bool
	}{"whole": {item(`{"context":"The request"}`), true}, "broken": {item(`{"context":7}`), false}, "gone": {"nope", false}} {
		run := domain.RoutineRun{ID: domain.NewID(), RoutineID: r.ID, Trigger: domain.TriggerWebhook, StartedAt: f.svc.now(), ScheduledFor: f.svc.now(), Status: domain.RunError, ItemID: &c.item, Senders: []string{"anna@muster.example"}}
		f.must(t, f.st.CreateRoutineRun(ctx, run))
		before := f.enq.count()
		_, err := f.svc.RetryRun(ctx, run.ID, func(string) {})
		if (err == nil) != c.ok || f.enq.count()-before != map[bool]int{true: 1, false: 0}[c.ok] {
			t.Errorf("%s: %v, %d runs", name, err, f.enq.count()-before)
		}
		if c.ok && (f.enq.last().Context != "The request" || !slices.Equal(f.enq.last().Senders, run.Senders)) {
			t.Errorf("context %q, senders %q", f.enq.last().Context, f.enq.last().Senders)
		}
	}
}

type enqueueHook struct {
	*fakeEnq
	enqueued func(runID string)
}

func (h enqueueHook) EnqueueRoutine(ctx context.Context, r domain.Routine, run domain.RoutineRun) error {
	h.enqueued(run.ID)
	return h.fakeEnq.EnqueueRoutine(ctx, r, run)
}

func TestARetryNamesItsRunBeforeItIsEnqueued(t *testing.T) {
	t.Parallel()
	f, ctx := newFixture(t), context.Background()
	r := f.with(t, domain.RoutineOptions{})
	old, err := f.svc.RunNow(ctx, r.ID)
	f.must(t, err)
	var steps []string
	f.svc.enq = enqueueHook{f.enq, func(id string) { steps = append(steps, "enqueued "+id) }}
	run, err := f.svc.RetryRun(ctx, old.ID, func(id string) { steps = append(steps, "named "+id) })
	if want := []string{"named " + run.ID, "enqueued " + run.ID}; err != nil || !slices.Equal(steps, want) {
		t.Fatalf("%q %v", steps, err)
	}
}
