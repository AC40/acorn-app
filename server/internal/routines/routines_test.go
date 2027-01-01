package routines

import (
	"context"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"acorn/internal/domain"
)

func mustTime(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t
}

func TestNextCronTimezone(t *testing.T) {
	t.Parallel()
	s := domain.Schedule{Type: domain.ScheduleCron, Cron: "0 8 * * *", Timezone: "Europe/Berlin"}
	n := Next(s, mustTime("2026-12-17T10:00:00Z"), nil)
	if n == nil || !n.Equal(mustTime("2026-12-18T07:00:00Z")) {
		t.Fatalf("next %v", n)
	}
	n = Next(s, mustTime("2026-07-01T00:00:00Z"), nil)
	if !n.Equal(mustTime("2026-07-01T06:00:00Z")) {
		t.Fatalf("summer next %v", n)
	}
	if err := Validate(domain.Schedule{Type: "cron", Cron: "61 * * * *"}); err == nil {
		t.Fatal("bad cron accepted")
	}
	if err := Validate(domain.Schedule{Type: "cron", Cron: "0 * * * *", Timezone: "Mars/Base"}); err == nil {
		t.Fatal("bad tz accepted")
	}
}

func TestNextWhenTheClocksChange(t *testing.T) {
	for _, c := range []struct {
		cron, from string
		want       []string
	}{
		{"30 2 * * *", "2026-03-28T00:00:00Z", []string{"2026-03-28T01:30:00Z", "2026-03-29T01:30:00Z", "2026-03-30T00:30:00Z"}},
		{"30 2 * * *", "2026-10-24T00:00:00Z", []string{"2026-10-24T00:30:00Z", "2026-10-25T00:30:00Z", "2026-10-26T01:30:00Z"}},
		{"0,30 2,3 * * *", "2026-03-29T00:00:00Z", []string{"2026-03-29T01:00:00Z", "2026-03-29T01:30:00Z", "2026-03-30T00:00:00Z"}},
		{"30 2 * * *", "2026-03-29T01:05:00Z", []string{"2026-03-29T01:30:00Z"}},
		{"30 2 * * *", "2026-10-25T01:10:00Z", []string{"2026-10-26T01:30:00Z"}},
		{"0 * * * *", "2026-10-24T23:30:00Z", []string{"2026-10-25T00:00:00Z", "2026-10-25T01:00:00Z", "2026-10-25T02:00:00Z"}},
		{"0 * * * *", "2026-03-29T00:30:00Z", []string{"2026-03-29T01:00:00Z", "2026-03-29T02:00:00Z"}},
		{"@daily", "2026-03-28T22:00:00Z", []string{"2026-03-28T23:00:00Z", "2026-03-29T22:00:00Z"}},
		{"0 8 * * 1-5", "2026-03-27T12:00:00Z", []string{"2026-03-30T06:00:00Z"}},
		{"0 8 1 1 *", "2026-03-27T12:00:00Z", []string{"2027-01-01T07:00:00Z", "2028-01-01T07:00:00Z"}},
		{"0 0 30 2 *", "2026-03-27T12:00:00Z", nil},
	} {
		s := domain.Schedule{Type: domain.ScheduleCron, Cron: c.cron, Timezone: "Europe/Berlin"}
		at := mustTime(c.from)
		if c.want == nil && Next(s, at, nil) != nil {
			t.Errorf("%s: runs", c.cron)
		}
		for i, want := range c.want {
			n := Next(s, at, nil)
			if n == nil || !n.Equal(mustTime(want)) {
				t.Errorf("%s from %s, %d: %v, want %s", c.cron, c.from, i, n, want)
				break
			}
			at = *n
		}
	}
}

func TestNextIntervalAndOnce(t *testing.T) {
	t.Parallel()
	now := mustTime("2026-12-17T10:00:00Z")
	iv := domain.Schedule{Type: domain.ScheduleInterval, EverySeconds: 3600}
	if n := Next(iv, now, nil); !n.Equal(now.Add(time.Hour)) {
		t.Fatalf("first %v", n)
	}
	last := now.Add(-150 * time.Minute)
	if n := Next(iv, now, &last); !n.Equal(mustTime("2026-12-17T10:30:00Z")) {
		t.Fatalf("skip missed %v", n)
	}
	at := now.Add(time.Minute)
	once := domain.Schedule{Type: domain.ScheduleOnce, At: &at}
	if n := Next(once, now, nil); !n.Equal(at) {
		t.Fatalf("once %v", n)
	}
	if n := Next(once, at, nil); n != nil {
		t.Fatalf("once again %v", n)
	}
	if err := Validate(domain.Schedule{Type: "interval", EverySeconds: 5}); err == nil {
		t.Fatal("tiny interval accepted")
	}
}

func TestHuman(t *testing.T) {
	t.Parallel()
	cases := map[string]domain.Schedule{
		"Every 4 hours":                      {Type: "cron", Cron: "0 */4 * * *"},
		"Every day at 08:00 (Europe/Berlin)": {Type: "cron", Cron: "0 8 * * *", Timezone: "Europe/Berlin"},
		"Weekdays at 09:30":                  {Type: "cron", Cron: "30 9 * * 1-5"},
		"Every Monday, Thursday at 07:00":    {Type: "cron", Cron: "0 7 * * 1,4"},
		"Every 15 minutes":                   {Type: "cron", Cron: "*/15 * * * *"},
		"On the 1st of every month at 06:00": {Type: "cron", Cron: "0 6 1 * *"},
		"Every 2 hours":                      {Type: "interval", EverySeconds: 7200},
		"Every day":                          {Type: "interval", EverySeconds: 86400},
		"Every 90 minutes":                   {Type: "interval", EverySeconds: 5400},
		"Every day at 08:00, 12:00, 18:00":   {Type: "cron", Cron: "0 8,12,18 * * *"},
		"Cron 0 0 1 1 *":                     {Type: "cron", Cron: "0 0 1 1 *"},
	}
	for want, s := range cases {
		if got := Human(s); got != want {
			t.Errorf("%+v: got %q want %q", s, got, want)
		}
	}
}

type fakeEnq struct {
	mu      sync.Mutex
	runs    []domain.RoutineRun
	notes   []string
	stopped []string
	known   bool
	cards   []domain.RoutineNoticeData
	cardTxt []string
}

func (f *fakeEnq) PostRoutineNotice(ctx context.Context, botID, text string, d domain.RoutineNoticeData) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cards, f.cardTxt = append(f.cards, d), append(f.cardTxt, text)
	return "card-" + d.Event, nil
}

func (f *fakeEnq) card() (domain.RoutineNoticeData, string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.cards) == 0 {
		return domain.RoutineNoticeData{}, ""
	}
	return f.cards[len(f.cards)-1], f.cardTxt[len(f.cardTxt)-1]
}

func (f *fakeEnq) EnqueueRoutine(ctx context.Context, r domain.Routine, run domain.RoutineRun) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.runs = append(f.runs, run)
	return nil
}

func (f *fakeEnq) RunRestored(string) bool { return false }

func (f *fakeEnq) CanRun(b domain.Brain) bool { return b.Kind != "gone" }

func (f *fakeEnq) StopRoutineRun(ctx context.Context, botID, runID string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stopped = append(f.stopped, runID)
	return f.known
}

func (f *fakeEnq) PostRoutineNote(ctx context.Context, botID, code, text string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.notes = append(f.notes, text)
	return nil
}

func (f *fakeEnq) RunLost(ctx context.Context, botID, runID, text string) error {
	return f.PostRoutineNote(ctx, botID, "routine_lost", text)
}

func (f *fakeEnq) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.runs)
}

func (f *fakeEnq) last() domain.RoutineRun {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.runs[len(f.runs)-1]
}

func TestSchedulerFiresAndNotifies(t *testing.T) {
	t.Parallel()
	f, ctx := newFixture(t), context.Background()
	r, err := f.svc.Create(ctx, domain.RoutineInput{BotID: f.bot.ID, Name: "Check mail", Prompt: "Check mail",
		Triggers: []domain.Trigger{{Type: domain.TriggerSchedule, Schedule: &domain.Schedule{Type: "interval", EverySeconds: 600}}}, Enabled: true}, "user")
	f.must(t, err)
	if r.HumanSchedule != "Every 10 minutes" || r.NextRunAt == nil {
		t.Fatalf("%+v", r)
	}
	f.svc.tick(ctx)
	if f.enq.count() != 0 {
		t.Fatal("fired early")
	}
	f.advance(11 * time.Minute)
	f.svc.tick(ctx)
	if f.enq.count() != 1 {
		t.Fatalf("runs %d", f.enq.count())
	}
	if next := f.get(t, r.ID).NextRunAt; next == nil || !next.After(f.svc.now()) {
		t.Fatalf("next not advanced %v", next)
	}
	runNow := func() string {
		run, err := f.svc.RunNow(ctx, r.ID)
		f.must(t, err)
		return run.ID
	}
	f.svc.FinishRun(ctx, f.enq.last().ID, RunResult{OK: true, FinalText: NothingToReport})
	if ns := f.notes(t); len(ns) != 0 {
		t.Fatalf("notified for nothing: %v", ns)
	}
	f.svc.FinishRun(ctx, runNow(), RunResult{OK: true, FinalText: "You have 3 new invoices."})
	if ns := f.notes(t); len(ns) != 1 || ns[0].Title != "Check mail" {
		t.Fatalf("notifications %v", ns)
	}
	f.svc.FinishRun(ctx, runNow(), RunResult{OK: true, FinalText: "You have 4 new invoices.", Notified: true})
	if ns := f.notes(t); len(ns) != 1 {
		t.Fatalf("notified twice: %v", ns)
	}
	f.svc.FinishRun(ctx, runNow(), RunResult{FinalText: "I read the first mail.", Notified: true, Reason: "the brain is not available"})
	if ns := f.notes(t); len(ns) != 2 || ns[0].Title != "Check mail failed" || ns[0].Body != "the brain is not available" {
		t.Fatalf("a failed run was not reported with its reason: %v", ns)
	}
	if runs := f.runs(t, r.ID); len(runs) != 4 || runs[0].Status != domain.RunError {
		t.Fatalf("runs %+v", runs)
	}
}

func TestTheAppHidesTheSameMarker(t *testing.T) {
	swift, err := os.ReadFile("../../../apple/AcornKit/Sources/AcornKit/PlainText.swift")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(swift), `quietAnswerMarker = "`+NothingToReport+`"`) {
		t.Errorf("the app does not know %q as the answer that says nothing", NothingToReport)
	}
}
