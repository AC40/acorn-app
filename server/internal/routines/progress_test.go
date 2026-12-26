package routines

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"acorn/internal/domain"
)

func hourly() domain.Trigger {
	return domain.Trigger{Type: domain.TriggerSchedule, Schedule: &domain.Schedule{Type: domain.ScheduleInterval, EverySeconds: 3600}}
}

func (f *fixture) with(t *testing.T, o domain.RoutineOptions, ts ...domain.Trigger) domain.Routine {
	t.Helper()
	if len(ts) == 0 {
		ts = []domain.Trigger{hourly()}
	}
	r, err := f.svc.Create(context.Background(), domain.RoutineInput{BotID: f.bot.ID, Name: "News", Prompt: "Read the news.",
		Triggers: ts, Enabled: true, Notify: domain.NotifyAlways, RoutineOptions: o}, "user")
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func (f *fixture) get(t *testing.T, id string) domain.Routine {
	t.Helper()
	r, err := f.svc.Get(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func (f *fixture) runs(t *testing.T, id string) []domain.RoutineRun {
	t.Helper()
	rs, err := f.svc.Runs(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return rs
}

func (f *fixture) notes(t *testing.T) []domain.Notification {
	t.Helper()
	ns, err := f.st.Notifications(context.Background(), 50)
	if err != nil {
		t.Fatal(err)
	}
	return ns
}

func TestMissedRunOnceRunsLateForAll(t *testing.T) {
	t.Parallel()
	f, ctx := newFixture(t), context.Background()
	r := f.with(t, domain.RoutineOptions{})
	f.advance(3*time.Hour + 10*time.Minute) // due at 1h, 2h and 3h
	f.svc.tick(ctx)
	if f.enq.count() != 1 {
		t.Fatalf("%d runs, want one for all", f.enq.count())
	}
	run := f.enq.last()
	if run.Missed != 2 || !strings.Contains(domain.Deref(run.Detail), "3 missed runs") {
		t.Fatalf("run %+v", run)
	}
	got := f.get(t, r.ID)
	if got.MissedRuns == nil || got.MissedRuns.Count != 2 || got.RunCount != 1 {
		t.Fatalf("missed %+v count %d", got.MissedRuns, got.RunCount)
	}
	if got.NextRunAt == nil || !got.NextRunAt.After(f.svc.now()) {
		t.Fatalf("next %v", got.NextRunAt)
	}
	// The next run on time clears the note.
	f.advance(time.Hour)
	f.svc.tick(ctx)
	if f.enq.count() != 2 || f.get(t, r.ID).MissedRuns != nil {
		t.Fatalf("%d runs, missed %+v", f.enq.count(), f.get(t, r.ID).MissedRuns)
	}
}

// Two overdue schedules of one routine make one late run, not two.
func TestMissedTwoSchedulesOneLateRun(t *testing.T) {
	t.Parallel()
	f, ctx := newFixture(t), context.Background()
	f.with(t, domain.RoutineOptions{}, hourly(), hourly())
	f.advance(90 * time.Minute)
	f.svc.tick(ctx)
	f.svc.tick(ctx)
	if f.enq.count() != 1 {
		t.Fatalf("%d runs", f.enq.count())
	}
}

func TestALittleLateIsOnTime(t *testing.T) {
	t.Parallel()
	f, ctx := newFixture(t), context.Background()
	r := f.with(t, domain.RoutineOptions{Missed: domain.MissedSkip})
	f.advance(time.Hour + time.Minute)
	f.svc.tick(ctx)
	if f.enq.count() != 1 || f.get(t, r.ID).MissedRuns != nil {
		t.Fatalf("%d runs", f.enq.count())
	}
}

func TestMissedSkip(t *testing.T) {
	t.Parallel()
	f, ctx := newFixture(t), context.Background()
	r := f.with(t, domain.RoutineOptions{Missed: domain.MissedSkip})
	f.advance(2*time.Hour + 10*time.Minute)
	f.svc.tick(ctx)
	if f.enq.count() != 0 {
		t.Fatal("it ran")
	}
	runs := f.runs(t, r.ID)
	if len(runs) != 1 || runs[0].Status != domain.RunSkipped || runs[0].Missed != 2 || !strings.Contains(domain.Deref(runs[0].Reason), "server was off") {
		t.Fatalf("runs %+v", runs)
	}
	if m := f.get(t, r.ID).MissedRuns; m == nil || m.Count != 2 {
		t.Fatalf("missed %+v", m)
	}
	if len(f.notes(t)) != 0 {
		t.Fatal("skip must be silent")
	}
	// Missed again: the counts add up. Run now clears them.
	f.advance(2 * time.Hour)
	f.svc.tick(ctx)
	if m := f.get(t, r.ID).MissedRuns; m == nil || m.Count != 4 {
		t.Fatalf("missed %+v", m)
	}
	if _, err := f.svc.RunNow(ctx, r.ID); err != nil {
		t.Fatal(err)
	}
	if got := f.get(t, r.ID); got.MissedRuns != nil || got.RunCount != 0 {
		t.Fatalf("after run now: %+v count %d", got.MissedRuns, got.RunCount)
	}
}

func TestMissedTell(t *testing.T) {
	t.Parallel()
	f, ctx := newFixture(t), context.Background()
	at := f.svc.now().Add(time.Hour)
	r := f.with(t, domain.RoutineOptions{Missed: domain.MissedTell},
		domain.Trigger{Type: domain.TriggerSchedule, Schedule: &domain.Schedule{Type: domain.ScheduleOnce, At: &at}})
	f.advance(5 * time.Hour)
	f.svc.tick(ctx)
	d, text := f.enq.card()
	if f.enq.count() != 0 || d.Event != domain.NoticeMissed || d.Quiet || !strings.Contains(text, "did not run") {
		t.Fatalf("card %+v %q", d, text)
	}
	ns := f.notes(t)
	if len(ns) != 1 || domain.Deref(ns[0].ItemID) != "card-missed" {
		t.Fatalf("notifications %+v", ns)
	}
	got := f.get(t, r.ID)
	if got.Enabled {
		t.Fatal("a one-time routine that was missed is still on")
	}
	if m := got.MissedRuns; m == nil || domain.Deref(m.ItemID) != "card-missed" {
		t.Fatalf("the missed runs do not name their card: %+v", m)
	}
}

func TestScheduleFailuresPause(t *testing.T) {
	t.Parallel()
	f, ctx := newFixture(t), context.Background()
	r := f.with(t, domain.RoutineOptions{})
	step := func(res RunResult) {
		f.advance(time.Hour)
		f.svc.tick(ctx)
		f.svc.FinishRun(ctx, f.enq.last().ID, res)
	}
	bad := RunResult{Reason: "no credit left"}
	for range MaxRunFailures - 1 {
		step(bad)
	}
	step(RunResult{Cancelled: true})                                      // stopped by hand: not a failure
	step(RunResult{Held: true, Reason: "The spending limit is reached."}) // no fault of the routine
	step(RunResult{OK: true, FinalText: "fine"})
	if s := f.get(t, r.ID).Triggers[0].State; s.Failures != 0 {
		t.Fatalf("a good run did not clear the count: %d", s.Failures)
	}
	for range MaxRunFailures - 1 {
		step(bad)
	}
	if f.get(t, r.ID).Triggers[0].Paused {
		t.Fatal("paused too early")
	}
	before := len(f.notes(t))
	step(bad)
	got := f.get(t, r.ID)
	tr := got.Triggers[0]
	if !tr.Paused || tr.State.PausedReason == nil || !strings.Contains(*tr.State.PausedReason, "no credit left") || got.NextRunAt != nil {
		t.Fatalf("not paused: %+v next %v", tr, got.NextRunAt)
	}
	if domain.Deref(tr.State.PausedItemID) != "card-paused" {
		t.Fatalf("the pause does not name its card: %+v", tr.State)
	}
	if d, _ := f.enq.card(); d.Event != domain.NoticePaused || domain.Deref(d.TriggerID) != tr.ID {
		t.Fatalf("card %+v", d)
	}
	if n := len(f.notes(t)) - before; n != 1 {
		t.Fatalf("%d notifications for the pause, want 1", n)
	}
	n := f.enq.count()
	f.advance(5 * time.Hour)
	f.svc.tick(ctx)
	if f.enq.count() != n {
		t.Fatal("a paused schedule ran")
	}
	// Resume.
	ts := got.Triggers
	ts[0].Paused = false
	got, err := f.svc.Update(ctx, r.ID, domain.RoutinePatch{Triggers: &ts})
	if err != nil {
		t.Fatal(err)
	}
	if s := got.Triggers[0]; s.Paused || s.State.PausedReason != nil || s.State.PausedItemID != nil || s.State.Failures != 0 || got.NextRunAt == nil {
		t.Fatalf("after resume %+v", s)
	}
}

func TestEndsAfterRuns(t *testing.T) {
	t.Parallel()
	f, ctx := newFixture(t), context.Background()
	r := f.with(t, domain.RoutineOptions{MaxRuns: 2})
	for range 4 {
		f.advance(time.Hour + 2076*time.Microsecond + 5) // a real clock is never even; the store keeps milliseconds
		f.svc.tick(ctx)
	}
	if f.enq.count() != 2 {
		t.Fatalf("%d runs", f.enq.count())
	}
	got := f.get(t, r.ID)
	if got.Enabled || got.EndedReason != domain.EndedRuns || got.EndedAt == nil || got.NextRunAt != nil {
		t.Fatalf("not ended: %+v", got.RoutineProgress)
	}
	if d, _ := f.enq.card(); d.Event != "" {
		t.Fatal("the end was told before the last run was over")
	}
	f.svc.FinishRun(ctx, f.enq.last().ID, RunResult{OK: true, FinalText: "x"})
	if d, text := f.enq.card(); d.Event != domain.NoticeEnded || !d.Quiet || !strings.Contains(text, "ran 2 times") {
		t.Fatalf("card %+v %q", d, text)
	}
	// Turned on again it counts from zero.
	got, err := f.svc.Update(ctx, r.ID, domain.RoutinePatch{Enabled: domain.Ptr(true)})
	if err != nil || got.RunCount != 0 || got.EndedAt != nil || got.NextRunAt == nil {
		t.Fatalf("on again: %v %+v", err, got.RoutineProgress)
	}
}

func TestEndDate(t *testing.T) {
	t.Parallel()
	f, ctx := newFixture(t), context.Background()
	end := f.svc.now().Add(90 * time.Minute)
	r := f.with(t, domain.RoutineOptions{EndsAt: &end})
	f.advance(time.Hour)
	f.svc.tick(ctx) // the only run before the end
	if f.enq.count() != 1 || f.get(t, r.ID).Enabled {
		t.Fatalf("%d runs, enabled %v", f.enq.count(), f.get(t, r.ID).Enabled)
	}
	past := f.svc.now().Add(-time.Hour)
	_, err := f.svc.Update(ctx, r.ID, domain.RoutinePatch{Enabled: domain.Ptr(true),
		RoutineOptionsPatch: domain.RoutineOptionsPatch{EndsAt: domain.Some(past)}})
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("a past end date was taken: %v", err)
	}

	// With a webhook the routine lives until the date itself.
	end2 := f.svc.now().Add(30 * time.Minute)
	r2 := f.with(t, domain.RoutineOptions{EndsAt: &end2}, domain.Trigger{Type: domain.TriggerWebhook})
	f.svc.tick(ctx)
	if !f.get(t, r2.ID).Enabled {
		t.Fatal("ended too early")
	}
	f.advance(31 * time.Minute)
	f.svc.tick(ctx)
	if got := f.get(t, r2.ID); got.Enabled || got.EndedReason != domain.EndedDate {
		t.Fatalf("not ended %+v", got.RoutineProgress)
	}
}

func TestReportsAreRemembered(t *testing.T) {
	t.Parallel()
	f, ctx := newFixture(t), context.Background()
	r := f.with(t, domain.RoutineOptions{})
	run := func(res RunResult) {
		x, err := f.svc.RunNow(ctx, r.ID)
		if err != nil {
			t.Fatal(err)
		}
		f.svc.FinishRun(ctx, x.ID, res)
		f.advance(time.Minute)
	}
	run(RunResult{OK: true, FinalText: "Invoice 12 is due."})
	run(RunResult{OK: true, FinalText: NothingToReport})
	run(RunResult{Reason: "broken"})
	run(RunResult{OK: true, FinalText: NothingToReport, Told: "Bill: 13 is due."})
	reps, err := f.svc.Reports(ctx, r.ID)
	if err != nil || len(reps) != 2 || reps[0].Text != "Bill: 13 is due." || reps[1].Text != "Invoice 12 is due." {
		t.Fatalf("reports %+v %v", reps, err)
	}
	if f.get(t, r.ID).ReportCount != 2 {
		t.Fatal("count")
	}
	if err := f.svc.ForgetReports(ctx, r.ID); err != nil || f.get(t, r.ID).ReportCount != 0 {
		t.Fatalf("not forgotten: %v", err)
	}
	if _, err := f.svc.Update(ctx, r.ID, domain.RoutinePatch{RoutineOptionsPatch: domain.RoutineOptionsPatch{Remember: domain.Ptr(false)}}); err != nil {
		t.Fatal(err)
	}
	run(RunResult{OK: true, FinalText: "Invoice 14 is due."})
	if f.get(t, r.ID).ReportCount != 0 {
		t.Fatal("remembered although it is off")
	}
}

func TestDeleteStopsRuns(t *testing.T) {
	t.Parallel()
	f, ctx := newFixture(t), context.Background()
	r := f.with(t, domain.RoutineOptions{})
	x, _ := f.svc.RunNow(ctx, r.ID)
	if err := f.svc.Delete(ctx, r.ID); err != nil {
		t.Fatal(err)
	}
	if len(f.enq.stopped) != 1 || f.enq.stopped[0] != x.ID {
		t.Fatalf("stopped %v", f.enq.stopped)
	}
}

// A restart cuts off a run beside the chat: the thread and a notification
// say so. A run in the chat is the engine's to finish.
func TestLostRunBeside(t *testing.T) {
	t.Parallel()
	for _, beside := range []bool{true, false} {
		f, ctx := newFixture(t), context.Background()
		r := f.with(t, domain.RoutineOptions{Beside: beside})
		if _, err := f.svc.RunNow(ctx, r.ID); err != nil {
			t.Fatal(err)
		}
		f.svc.endLostRuns(ctx, f.svc.now().Add(-time.Minute))
		if run, err := f.st.RoutineRun(ctx, f.enq.last().ID); err != nil || run.Status != domain.RunRunning || len(f.enq.notes) != 0 {
			t.Fatalf("beside %v: a run from after the start %+v %v", beside, run, err)
		}
		f.svc.endLostRuns(ctx, f.svc.now())
		run, err := f.st.RoutineRun(ctx, f.enq.last().ID)
		if err != nil || run.Status != domain.RunError || !strings.Contains(domain.Deref(run.Reason), "server stopped") {
			t.Fatalf("beside %v: run %+v %v", beside, run, err)
		}
		want := 0
		if beside {
			want = 1
		}
		if n, m := len(f.enq.notes), len(f.notes(t)); n != want || m != want {
			t.Fatalf("beside %v: %d notes and %d notifications, want %d", beside, n, m, want)
		}
		if beside && !strings.Contains(f.enq.notes[0], "did not finish") {
			t.Fatalf("note %q", f.enq.notes[0])
		}
	}
}

// A brain that names an agent and a provider is refused when somebody picks
// it. A routine that has one from before can still be paused.
func TestAnOddBrainFromBeforeMayStay(t *testing.T) {
	t.Parallel()
	f, ctx := newFixture(t), context.Background()
	odd := domain.Brain{Kind: "acp", AgentID: "claude-acp", Provider: "anthropic"}
	r := f.with(t, domain.RoutineOptions{})
	pick := domain.RoutinePatch{RoutineOptionsPatch: domain.RoutineOptionsPatch{Brain: domain.Some(odd)}}
	if _, err := f.svc.Update(ctx, r.ID, pick); err == nil {
		t.Error("the brain was taken")
	}
	r = f.get(t, r.ID)
	r.Brain = &odd
	f.must(t, f.st.UpdateRoutine(ctx, r))
	if _, err := f.svc.Update(ctx, r.ID, domain.RoutinePatch{Enabled: domain.Ptr(false)}); err != nil || f.get(t, r.ID).Enabled {
		t.Errorf("not paused: %v", err)
	}
}
