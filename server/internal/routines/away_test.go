package routines

import (
	"context"
	"strings"
	"testing"
	"time"

	"acorn/internal/appevents"
	"acorn/internal/domain"
	"acorn/internal/features"
)

func onceIn(f *fixture, d time.Duration) domain.Trigger {
	at := f.svc.now().Add(d)
	return domain.Trigger{Type: domain.TriggerSchedule, Schedule: &domain.Schedule{Type: domain.ScheduleOnce, At: &at}}
}

func (f *fixture) must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// feature turns Routines off or on, as the settings do.
func (f *fixture) feature(t *testing.T, on bool) {
	t.Helper()
	_, err := features.Set(context.Background(), f.st, f.svc.bus, map[string]bool{features.Routines: on}, func(string, bool) {
		if on {
			f.must(t, f.svc.FeatureOn(context.Background()))
		}
	})
	f.must(t, err)
}

func (f *fixture) enable(t *testing.T, id string, on bool) {
	t.Helper()
	_, err := f.svc.Update(context.Background(), id, domain.RoutinePatch{Enabled: &on})
	f.must(t, err)
}

// A one-time run whose time passed while its routine rested never comes late,
// whatever kept the routine from running and whatever else can start it.
func TestAOneTimeRunIsOverAfterATimeAway(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	daily := domain.Trigger{Type: domain.TriggerSchedule, Schedule: &domain.Schedule{Type: domain.ScheduleInterval, EverySeconds: 86400}}
	for away, c := range map[string]struct {
		missed string
		leave  func(t *testing.T, f *fixture, id string)
		back   func(t *testing.T, f *fixture, id string)
		// A user who turns on a routine finds it on, also when nothing is left to run.
		staysOn bool
	}{
		"the server was off, skip":         {missed: domain.MissedSkip},
		"the server was off, tell":         {missed: domain.MissedTell},
		"routines were turned off":         {leave: func(t *testing.T, f *fixture, _ string) { f.feature(t, false) }, back: func(t *testing.T, f *fixture, _ string) { f.feature(t, true) }},
		"the routine was turned off":       {leave: func(t *testing.T, f *fixture, id string) { f.enable(t, id, false) }, back: func(t *testing.T, f *fixture, id string) { f.enable(t, id, true) }, staysOn: true},
		"the routine was deleted":          {leave: func(t *testing.T, f *fixture, id string) { f.must(t, f.svc.Delete(ctx, id)) }, back: func(t *testing.T, f *fixture, id string) { _, err := f.svc.Restore(ctx, id); f.must(t, err) }},
		"the server went back to a backup": {back: func(t *testing.T, f *fixture, _ string) { f.must(t, AfterBackup(ctx, f.st, f.svc.now())) }},
	} {
		for with, others := range map[string][]domain.Trigger{"alone": nil, "a webhook": {{Type: domain.TriggerWebhook}}, "a daily run": {daily}} {
			t.Run(away+", "+with, func(t *testing.T) {
				f := newFixture(t)
				r := f.with(t, domain.RoutineOptions{Missed: c.missed}, append([]domain.Trigger{onceIn(f, time.Hour)}, others...)...)
				if c.leave != nil {
					c.leave(t, f, r.ID)
				}
				f.advance(3 * time.Hour)
				if c.back != nil {
					c.back(t, f, r.ID)
				}
				f.svc.tick(ctx)
				f.advance(time.Minute)
				f.svc.tick(ctx)
				if f.enq.count() != 0 {
					t.Fatalf("it ran late: %+v", f.enq.last())
				}
				if got := f.get(t, r.ID); got.Enabled != (c.staysOn || others != nil) || got.Triggers[0].Paused {
					t.Fatalf("on %v, %+v", got.Enabled, got.Triggers[0])
				}
			})
		}
	}
}

func TestTwoMissedOneTimeRunsAreOneLateRun(t *testing.T) {
	t.Parallel()
	f, ctx := newFixture(t), context.Background()
	r := f.with(t, domain.RoutineOptions{}, onceIn(f, time.Hour), onceIn(f, 2*time.Hour))
	f.advance(3 * time.Hour)
	f.svc.tick(ctx)
	f.svc.tick(ctx)
	if f.enq.count() != 1 || f.enq.last().Missed != 1 {
		t.Fatalf("%d runs, last %+v", f.enq.count(), f.enq.last())
	}
	if f.get(t, r.ID).Enabled {
		t.Fatal("still on, with nothing left to run")
	}
}

func TestAQuickUndoOfADeleteKeepsTheRunOfThatMinute(t *testing.T) {
	t.Parallel()
	f, ctx := newFixture(t), context.Background()
	r := f.with(t, domain.RoutineOptions{}, onceIn(f, time.Minute))
	f.must(t, f.svc.Delete(ctx, r.ID))
	f.advance(2 * time.Minute)
	_, err := f.svc.Restore(ctx, r.ID)
	f.must(t, err)
	f.svc.tick(ctx)
	if f.enq.count() != 1 {
		t.Fatalf("%d runs", f.enq.count())
	}
}

// A one-time run for a moment that has just passed starts at once. That is
// what "now" in an app comes to.
func TestANewOneTimeRunForAPassedMomentStarts(t *testing.T) {
	t.Parallel()
	f, ctx := newFixture(t), context.Background()
	f.with(t, domain.RoutineOptions{Missed: domain.MissedSkip}, onceIn(f, -10*time.Minute))
	f.svc.tick(ctx)
	f.svc.tick(ctx)
	if f.enq.count() != 1 {
		t.Fatalf("%d runs", f.enq.count())
	}
}

// Another name must not cost the run that is due.
func TestAnEditKeepsADueRun(t *testing.T) {
	t.Parallel()
	f, ctx := newFixture(t), context.Background()
	r := f.with(t, domain.RoutineOptions{}, onceIn(f, time.Hour), hourly())
	f.advance(time.Hour + time.Second)
	_, err := f.svc.Update(ctx, r.ID, domain.RoutinePatch{Name: domain.Ptr("Better name")})
	f.must(t, err)
	f.svc.tick(ctx)
	if f.enq.count() != 2 {
		t.Fatalf("%d runs, want the one-time and the hourly one", f.enq.count())
	}
}

// The server paused the trigger and says why. Turning things off and on is no
// repair: the reason stays until the user resumes the trigger.
func TestAPausedEventTriggerKeepsItsReason(t *testing.T) {
	t.Parallel()
	for name, offAndOn := range map[string]func(t *testing.T, w *world, id string){
		"all routines": func(t *testing.T, w *world, _ string) { w.feature(t, false); w.feature(t, true) },
		"this routine": func(t *testing.T, w *world, id string) { w.enable(t, id, false); w.enable(t, id, true) },
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			r := w.create(t, onIssues())
			w.check(t, r)
			w.answer(func(string) (int, string) { return 404, `{"message":"Not Found"}` })
			for range maxSignInFailures {
				w.check(t, r)
			}
			offAndOn(t, w, r.ID)
			if tr := w.trigger(t, r); !tr.Paused || !strings.Contains(domain.Deref(tr.State.PausedReason), "not found") || tr.State.LastError == nil {
				t.Fatalf("paused %v, %+v", tr.Paused, tr.State)
			}
		})
	}
}

// What a watch and an app remember is as old as the backup: nothing that
// happened between the backup and now is news.
func TestAfterABackupWatchesAndEventsStartFromNow(t *testing.T) {
	t.Parallel()
	w, ctx := newWorld(t), context.Background()
	w.env.set("one", nil)
	r := w.create(t, onIssues(), watchTrigger(domain.WatchSource{Kind: domain.WatchCommand, Command: "x"}))
	check := func() {
		t.Helper()
		for _, tr := range r.Triggers {
			w.must(t, w.svc.CheckNow(ctx, r.ID, tr.ID))
		}
	}
	check()
	w.advance(time.Hour)
	at := w.clock
	w.answer(func(string) (int, string) { return 200, issues(at, 7) })
	w.env.set("two", nil)
	w.advance(time.Hour)
	w.must(t, AfterBackup(ctx, w.st, w.svc.now()))
	check()
	if n := len(w.runs()); n != 0 {
		t.Fatalf("%d runs for the time between the backup and now", n)
	}
	w.env.set("three", nil)
	check()
	if n := len(w.runs()); n != 1 {
		t.Fatalf("%d runs for what is new", n)
	}
}

func TestLeadTimeInWords(t *testing.T) {
	t.Parallel()
	for minutes, want := range map[int]string{15: "15 minutes", 60: "1 hour", 120: "2 hours", 1440: "1 day"} {
		c := domain.EventConfig{Source: appevents.Calendar, Events: []string{"event.starts_soon"}, LeadMinutes: minutes}
		if got := EventText(c, ""); got != "Calendar: "+want+" before an event" {
			t.Errorf("%d: %q", minutes, got)
		}
	}
}
