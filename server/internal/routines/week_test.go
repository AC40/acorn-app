package routines

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"acorn/internal/appevents"
	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/notify"
	"acorn/internal/store"
	"acorn/internal/store/storetest"
	"acorn/internal/usertz"
)

func schedule(expr string, next string) domain.Trigger {
	n := mustTime(next)
	return domain.Trigger{Type: domain.TriggerSchedule, Schedule: &domain.Schedule{Type: "cron", Cron: expr, Timezone: "Europe/Berlin"},
		State: domain.TriggerState{NextRunAt: &n}}
}

func routineWith(ts ...domain.Trigger) domain.Routine {
	r := domain.Routine{ID: "r"}
	r.Enabled, r.Triggers = true, ts
	return r
}

func TestUpcomingLimits(t *testing.T) {
	now, to := mustTime("2026-12-24T12:00:00Z"), mustTime("2026-12-30T23:00:00Z")
	count := func(r domain.Routine) (n int) {
		for _, ts := range upcoming(r, now, mustTime("2026-12-23T23:00:00Z"), to) {
			n += len(ts)
		}
		return n
	}
	daily := schedule("0 8 * * *", "2026-12-25T07:00:00Z")
	noon := schedule("0 12 * * *", "2026-12-25T11:00:00Z")
	if n := count(routineWith(daily, noon)); n != 12 {
		t.Fatalf("two a day: %d", n)
	}
	r := routineWith(daily, noon)
	r.MaxRuns, r.RunCount = 10, 7
	got := upcoming(r, now, now, to)
	if len(got[0]) != 2 || len(got[1]) != 1 {
		t.Fatalf("three runs are left, in the order of time: %v", got)
	}
	// The next week has none of them.
	if got := upcoming(r, now, to, to.AddDate(0, 0, 7)); len(got[0])+len(got[1]) != 0 {
		t.Fatalf("next week: %v", got)
	}
	r = routineWith(daily)
	end := mustTime("2026-12-26T07:00:00Z")
	r.EndsAt = &end
	if n := count(r); n != 2 {
		t.Fatalf("end: %d", n)
	}
	paused := daily
	paused.Paused = true
	off := routineWith(daily)
	off.Enabled = false
	if count(routineWith(paused)) != 0 || count(off) != 0 {
		t.Fatal("paused or off")
	}
	// A week in the future starts there, in step with the interval.
	n := mustTime("2026-12-24T12:10:00Z")
	iv := domain.Trigger{Type: domain.TriggerSchedule, Schedule: &domain.Schedule{Type: "interval", EverySeconds: 7200}, State: domain.TriggerState{NextRunAt: &n}}
	got = upcoming(routineWith(iv), now, mustTime("2027-01-10T00:00:00Z"), mustTime("2027-01-10T06:00:00Z"))
	if len(got[0]) != 3 || !got[0][0].Equal(mustTime("2027-01-10T00:10:00Z")) {
		t.Fatalf("interval: %v", got)
	}
}

func TestWeek(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(storetest.Dir(t), "a.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if err := st.SetSetting(ctx, usertz.SettingKey, "Europe/Berlin"); err != nil {
		t.Fatal(err)
	}
	bot := domain.Bot{ID: "b", Handle: "ada", Name: "Ada", ThreadID: "t", CreatedAt: domain.Now(), UpdatedAt: domain.Now()}
	if err := st.CreateBot(ctx, bot); err != nil {
		t.Fatal(err)
	}
	now := mustTime("2026-12-24T23:30:00Z") // 00:30 on the 25th in Berlin
	bus := events.NewBus(100)
	s := New(Deps{Store: st, Bus: bus, Notify: notify.New(st, bus), Engine: &fakeEnq{}, Env: &fakeEnv{}, Apps: struct{ EventSource }{},
		Sender: func(context.Context, string, domain.EventConfig, appevents.Event) string { return "" }})
	s.now = func() time.Time { return now }
	add := func(name, cron string) domain.Routine {
		in := domain.RoutineInput{BotID: "b", Name: name, Prompt: "x", Enabled: true,
			Triggers: []domain.Trigger{{Type: domain.TriggerSchedule, Schedule: &domain.Schedule{Type: "cron", Cron: cron, Timezone: "Europe/Berlin"}}}}
		r, err := s.Create(ctx, in, "user")
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	morning, often := add("Morning", "0 8 * * *"), add("Often", "*/5 9-17 * * *")
	run := func(id string, r domain.Routine, at string, status domain.RunStatus) {
		x := domain.RoutineRun{ID: id, RoutineID: r.ID, StartedAt: mustTime(at), ScheduledFor: mustTime(at), Status: status}
		if err := st.CreateRoutineRun(ctx, x); err != nil {
			t.Fatal(err)
		}
	}
	run("old", morning, "2026-12-24T07:00:00Z", domain.RunOK)
	run("late", morning, "2026-12-24T23:10:00Z", domain.RunError)

	w, err := s.Week(ctx, "", time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if !w.From.Equal(mustTime("2026-12-24T23:00:00Z")) || w.Timezone != "Europe/Berlin" {
		t.Fatalf("the week starts at midnight in Berlin: %+v", w)
	}
	if len(w.Runs) != 8 || w.Runs[0].Run == nil || w.Runs[0].Run.Status != domain.RunError || w.Runs[1].Run != nil ||
		!w.Runs[1].At.Equal(mustTime("2026-12-25T07:00:00Z")) {
		t.Fatalf("runs %+v", w.Runs)
	}
	if len(w.Bands) != 7 || w.Bands[0].RoutineID != often.ID || w.Bands[0].Count != 108 || w.Bands[0].EverySeconds != 300 ||
		!w.Bands[0].Last.Equal(mustTime("2026-12-25T16:55:00Z")) || w.Bands[0].Past {
		t.Fatalf("bands %+v", w.Bands)
	}
	// Seven days that end today: what was, and what is left of today.
	w, err = s.Week(ctx, "b", mustTime("2026-12-19T00:00:00Z"))
	if err != nil || len(w.Bands) != 1 || len(w.Runs) != 3 || w.Runs[0].Run.ID != "old" || w.Runs[2].Run != nil {
		t.Fatalf("last week %+v %v", w, err)
	}
	// Many runs that were are a band too.
	for i := range 20 {
		status := domain.RunOK
		if i%10 == 0 {
			status = domain.RunError
		}
		run("o"+string(rune('a'+i)), often, now.Add(-time.Duration(i)*time.Minute).Format(time.RFC3339), status)
	}
	w, _ = s.Week(ctx, "", time.Time{})
	if b := w.Bands[0]; !b.Past || b.Count != 20 || b.Failed != 2 || b.EverySeconds != 60 {
		t.Fatalf("past band %+v", b)
	}
}

// The clocks change on 28 March 2027: 08:00 stays 08:00.
func TestWeekOverTheChangeOfClocks(t *testing.T) {
	r := routineWith(schedule("0 8 * * *", "2027-03-27T07:00:00Z"))
	got := upcoming(r, mustTime("2027-03-27T00:00:00Z"), mustTime("2027-03-26T23:00:00Z"), mustTime("2027-03-29T22:00:00Z"))
	if len(got[0]) != 3 || !got[0][1].Equal(mustTime("2027-03-28T06:00:00Z")) {
		t.Fatalf("%v", got)
	}
}
