package routines

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/notify"
	"acorn/internal/store"
)

func mustTime(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t
}

func TestNextCronTimezone(t *testing.T) {
	s := domain.Schedule{Type: domain.ScheduleCron, Cron: "0 8 * * *", Timezone: "Europe/Berlin"}
	// 2026-12-17 10:00 UTC = 11:00 Berlin, so next 08:00 Berlin is tomorrow 07:00 UTC.
	n := Next(s, mustTime("2026-12-17T10:00:00Z"), nil)
	if n == nil || !n.Equal(mustTime("2026-12-18T07:00:00Z")) {
		t.Fatalf("next %v", n)
	}
	// Summer time: 08:00 Berlin = 06:00 UTC.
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

func TestNextIntervalAndOnce(t *testing.T) {
	now := mustTime("2026-12-17T10:00:00Z")
	iv := domain.Schedule{Type: domain.ScheduleInterval, EverySeconds: 3600}
	if n := Next(iv, now, nil); !n.Equal(now.Add(time.Hour)) {
		t.Fatalf("first %v", n)
	}
	last := now.Add(-150 * time.Minute) // missed two runs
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
	known   bool // StopRoutineRun answers true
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
	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "a.db"), store.NewDevSealer())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	bus := events.NewBus(64)
	svc := New(st, bus, notify.New(st, bus), nil)
	enq := &fakeEnq{}
	svc.SetEnqueuer(enq)
	clock := mustTime("2026-12-17T10:00:00Z")
	var cmu sync.Mutex
	svc.SetClock(func() time.Time { cmu.Lock(); defer cmu.Unlock(); return clock })

	now := domain.Now()
	bot := domain.Bot{ID: domain.NewID(), Handle: "r", Name: "R", ThreadID: domain.NewID(), CreatedAt: now, UpdatedAt: now}
	if err := st.CreateBot(ctx, bot); err != nil {
		t.Fatal(err)
	}
	r, err := svc.Create(ctx, domain.RoutineInput{BotID: bot.ID, Name: "Check mail", Prompt: "Check mail",
		Schedule: domain.Schedule{Type: "interval", EverySeconds: 600}, Enabled: true}, "user")
	if err != nil {
		t.Fatal(err)
	}
	if r.HumanSchedule != "Every 10 minutes" || r.NextRunAt == nil {
		t.Fatalf("%+v", r)
	}
	svc.tick(ctx)
	if len(enq.runs) != 0 {
		t.Fatal("fired early")
	}
	cmu.Lock()
	clock = clock.Add(11 * time.Minute)
	cmu.Unlock()
	svc.tick(ctx)
	if len(enq.runs) != 1 {
		t.Fatalf("runs %d", len(enq.runs))
	}
	got, _ := svc.Get(ctx, r.ID)
	if got.NextRunAt == nil || !got.NextRunAt.After(clock) {
		t.Fatalf("next not advanced %v", got.NextRunAt)
	}
	// on_findings: nothing to report -> no notification.
	svc.FinishRun(ctx, enq.runs[0].ID, RunResult{OK: true, FinalText: NothingToReport})
	ns, _ := st.Notifications(ctx, 10)
	if len(ns) != 0 {
		t.Fatalf("notified for nothing: %v", ns)
	}
	run2, _ := svc.RunNow(ctx, r.ID)
	svc.FinishRun(ctx, run2.ID, RunResult{OK: true, FinalText: "You have 3 new invoices."})
	ns, _ = st.Notifications(ctx, 10)
	if len(ns) != 1 || ns[0].Title != "Check mail" {
		t.Fatalf("notifications %v", ns)
	}
	// The bot told the user itself (notify_user): no second notification.
	run3, _ := svc.RunNow(ctx, r.ID)
	svc.FinishRun(ctx, run3.ID, RunResult{OK: true, FinalText: "You have 4 new invoices.", Notified: true})
	if ns, _ = st.Notifications(ctx, 10); len(ns) != 1 {
		t.Fatalf("notified twice: %v", ns)
	}
	// A failed run is always reported.
	run4, _ := svc.RunNow(ctx, r.ID)
	svc.FinishRun(ctx, run4.ID, RunResult{FinalText: "the brain is not available", Notified: true, Reason: "the brain is not available"})
	if ns, _ = st.Notifications(ctx, 10); len(ns) != 2 {
		t.Fatalf("a failed run was not reported: %v", ns)
	}
	runs, _ := svc.Runs(ctx, r.ID)
	if len(runs) != 4 || runs[0].Status != domain.RunError {
		t.Fatalf("runs %+v", runs)
	}
}
