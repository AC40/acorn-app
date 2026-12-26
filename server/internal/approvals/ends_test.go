package approvals

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/store"
	"acorn/internal/usertz"
)

// allowWith answers the only card with "always" and an end.
func allowWith(t *testing.T, s *Service, req Request, end domain.RuleEnd) (domain.ApprovalRequest, Decision) {
	t.Helper()
	done := make(chan Decision, 1)
	go func() { done <- s.Check(context.Background(), req) }()
	r := pendingOne(t, s)
	got, err := s.DecideWith(context.Background(), r.ID, Answer{Decision: domain.DecisionAllowAlways, Scope: &domain.RuleScope{Choice: ChoiceExact, End: end}}, "Mac")
	if err != nil {
		t.Fatal(err)
	}
	return got, <-done
}

func actionOf(t *testing.T, s *Service, req Request) domain.RuleAction {
	t.Helper()
	a, _, err := s.evaluate(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestRuleForAnHour(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.db")
	open := func() (*Service, *store.Store) {
		st, err := store.Open(context.Background(), path, store.NewDevSealer())
		if err != nil {
			t.Fatal(err)
		}
		bus := events.NewBus(100)
		return New(testDeps(st, bus)), st
	}
	ctx := context.Background()
	svc, st := open()
	b := domain.Bot{ID: domain.NewID(), Handle: "x", Name: "X", ThreadID: domain.NewID(), ApprovalPreset: domain.PresetCareful, CreatedAt: domain.Now(), UpdatedAt: domain.Now()}
	if err := st.CreateBot(ctx, b); err != nil {
		t.Fatal(err)
	}
	start := domain.Now()
	now := start
	svc.clock = func() time.Time { return now }
	req := execReq("make test")
	req.BotID = b.ID
	if r, d := allowWith(t, svc, req, domain.EndHour); !d.Allowed || r.RuleID == nil || r.RuleEnd != domain.EndHour {
		t.Fatalf("%+v %+v", r, d)
	}
	if rs, _ := svc.Rules(ctx); len(rs) != 1 || rs[0].Description != "Allow: make test" || !rs[0].Ends.At.Equal(start.Add(time.Hour)) {
		t.Fatalf("%+v", rs)
	}
	if now = start.Add(59 * time.Minute); actionOf(t, svc, req) != domain.ActionAllow {
		t.Fatal("the rule ended too early")
	}
	// The server restarts, and nobody told it that the hour is over.
	st.Close()
	svc, st = open()
	defer st.Close()
	svc.clock = func() time.Time { return now }
	if actionOf(t, svc, req) != domain.ActionAllow {
		t.Fatal("the restart ended the rule")
	}
	if now = start.Add(time.Hour); actionOf(t, svc, req) != domain.ActionAsk {
		t.Fatal("the rule did not end")
	}
	// The clock goes back: it stays ended.
	if now = start.Add(time.Minute); actionOf(t, svc, req) != domain.ActionAsk {
		t.Fatal("the rule came back with the clock")
	}
	rs, _ := svc.Rules(ctx)
	if len(rs) != 1 || rs[0].EndedAt == nil {
		t.Fatalf("not listed as ended: %+v", rs)
	}
	// A copy of the bot gets no rule that was made for a while.
	other := b
	other.ID, other.Handle, other.ThreadID = domain.NewID(), "y", domain.NewID()
	_ = st.CreateBot(ctx, other)
	if err := st.CopyBotAccess(ctx, b.ID, other.ID, now); err != nil {
		t.Fatal(err)
	}
	if rs, _ := svc.Rules(ctx); len(rs) != 1 {
		t.Fatalf("copied: %+v", rs)
	}
	if err := svc.pruneRules(ctx); err != nil {
		t.Fatal(err)
	}
	if rs, _ := svc.Rules(ctx); len(rs) != 1 {
		t.Fatal("removed too early")
	}
	now = start.Add(time.Hour + EndedRuleTime + time.Minute)
	_ = svc.pruneRules(ctx)
	if rs, _ := svc.Rules(ctx); len(rs) != 0 {
		t.Fatal("not cleaned up")
	}
}

// A clock set back before anybody saw the end must not make an hour longer.
func TestRuleEndsWhenTheClockIsSetBack(t *testing.T) {
	svc, _, b := newService(t)
	start := domain.Now()
	now := start
	svc.clock = func() time.Time { return now }
	req := execReq("make")
	req.BotID = b.ID
	allowWith(t, svc, req, domain.EndHour)
	if now = start.Add(-time.Minute); actionOf(t, svc, req) != domain.ActionAllow {
		t.Fatal("a small correction of the clock ended the rule")
	}
	if now = start.Add(-3 * time.Hour); actionOf(t, svc, req) != domain.ActionAsk {
		t.Fatal("the rule counts for four hours")
	}
}

func TestRuleForTodayEndsAtTheUsersMidnight(t *testing.T) {
	svc, st, _ := newService(t)
	ctx := context.Background()
	for _, c := range []struct{ zone, now, end string }{
		{"Europe/Berlin", "2026-07-01T20:30:00Z", "2026-07-01T22:00:00Z"},       // 22:30 there
		{"Europe/Berlin", "2026-07-01T22:30:00Z", "2026-07-02T22:00:00Z"},       // already the next day
		{"America/Los_Angeles", "2026-07-01T22:30:00Z", "2026-07-02T07:00:00Z"}, // 15:30
		{"Europe/Berlin", "2026-10-25T00:30:00Z", "2026-10-25T23:00:00Z"},       // a day of 25 hours
	} {
		if err := usertz.Set(ctx, st, c.zone); err != nil {
			t.Fatal(err)
		}
		now, _ := time.Parse(time.RFC3339, c.now)
		svc.clock = func() time.Time { return now }
		ends, _, err := svc.newEnds(ctx, domain.EndToday, nil)
		if err != nil || ends.At.Format(time.RFC3339) != c.end {
			t.Errorf("%s in %s: %v %v, want %s", c.now, c.zone, ends, err, c.end)
		}
	}
	// The user travels: the moment stays.
	now := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	svc.clock = func() time.Time { return now }
	_ = usertz.Set(ctx, st, "Europe/Berlin")
	r, err := svc.CreateRule(ctx, domain.ApprovalRuleInput{Action: domain.Ptr(domain.ActionAllow), End: domain.Ptr(domain.EndToday)})
	if err != nil {
		t.Fatal(err)
	}
	_ = usertz.Set(ctx, st, "Pacific/Auckland")
	if over, _ := svc.over(ctx, r, now.Add(9*time.Hour+59*time.Minute)); over {
		t.Fatal("ended with the new zone")
	}
}

func TestRuleForOneTask(t *testing.T) {
	svc, st, b := newService(t)
	ctx := context.Background()
	task := func(title string) domain.Task {
		x := domain.Task{ID: domain.NewID(), BatchID: "B", OwnerID: b.ID, WorkerID: b.ID, ThreadID: domain.NewID(), Kind: domain.TaskAgent, Title: title,
			State: domain.TaskRunning, StartedBy: "user", Report: domain.ReportUser, CreatedAt: domain.Now(), UpdatedAt: domain.Now()}
		if err := st.CreateTasks(ctx, []domain.Task{x}); err != nil {
			t.Fatal(err)
		}
		return x
	}
	mine, other := task("mine"), task("other")
	req := execReq("make")
	req.BotID, req.ThreadID = b.ID, mine.ThreadID
	r, d := allowWith(t, svc, req, domain.EndTask)
	if !d.Allowed || len(r.EndChoices) != 4 || r.EndChoices[2].Title != "Until this task ends" {
		t.Fatalf("%+v %+v", r.EndChoices, d)
	}
	elsewhere, chat := req, req
	elsewhere.ThreadID, chat.ThreadID = other.ThreadID, b.ThreadID
	if actionOf(t, svc, req) != domain.ActionAllow || actionOf(t, svc, elsewhere) != domain.ActionAsk || actionOf(t, svc, chat) != domain.ActionAsk {
		t.Fatal("the rule must count in its task and nowhere else")
	}
	// The task ends and starts again before anybody asks for the rule.
	mine.State = domain.TaskDone
	if err := st.UpdateTask(ctx, mine); err != nil {
		t.Fatal(err)
	}
	mine.State = domain.TaskRunning
	_ = st.UpdateTask(ctx, mine)
	if actionOf(t, svc, req) != domain.ActionAsk {
		t.Fatal("the rule came back with the task")
	}
}

func TestRuleForOneAnswer(t *testing.T) {
	svc, st, b := newService(t)
	stopped := false
	svc.Engine.(*fakeEngine).alive = func(string) bool { return !stopped }
	ctx := context.Background()
	turn := domain.Turn{ID: domain.NewID(), ThreadID: b.ThreadID, BotID: b.ID, Trigger: domain.TurnByUser, Status: domain.TurnRunning, StartedAt: domain.Now()}
	if err := st.CreateTurn(ctx, turn); err != nil {
		t.Fatal(err)
	}
	req := execReq("make")
	req.BotID, req.TurnID = b.ID, turn.ID
	done := make(chan Decision, 1)
	go func() { done <- svc.Check(ctx, req) }()
	r := pendingOne(t, svc)
	if r.EndChoices[2].Title != "Until this answer is done" {
		t.Fatalf("%+v", r.EndChoices)
	}
	for _, sc := range []domain.RuleScope{{Choice: ChoiceExact, End: "forever"}, {Choice: ChoiceExact, AllBots: true, End: domain.EndTask}} {
		if _, err := svc.DecideWith(ctx, r.ID, Answer{Decision: domain.DecisionAllowAlways, Scope: &sc}, "Mac"); err == nil {
			t.Fatalf("%+v was taken", sc)
		}
	}
	if _, err := svc.DecideWith(ctx, r.ID, Answer{Decision: domain.DecisionAllowAlways, Scope: &domain.RuleScope{Choice: ChoiceExact, End: domain.EndTask}}, "Mac"); err != nil {
		t.Fatal(err)
	}
	<-done
	next := req
	next.TurnID = domain.NewID()
	if actionOf(t, svc, req) != domain.ActionAllow || actionOf(t, svc, next) != domain.ActionAsk {
		t.Fatal("the rule must count in this answer only")
	}
	// The user stops the turn, and its end is not written down yet.
	if stopped = true; actionOf(t, svc, req) != domain.ActionAsk {
		t.Fatal("the rule counts in a stopped turn")
	}
	stopped = false
	if err := st.FinishTurn(ctx, turn.ID, domain.TurnCompleted, "", domain.Now()); err != nil {
		t.Fatal(err)
	}
	if actionOf(t, svc, req) != domain.ActionAsk {
		t.Fatal("the rule outlived the answer")
	}
	// An answer that comes when the work is over counts once and leaves no rule.
	got, err := svc.ruleFor(ctx, r, Answer{Decision: domain.DecisionAllowAlways, Scope: &domain.RuleScope{Choice: ChoiceExact, End: domain.EndTask}})
	if got != nil || err != nil {
		t.Fatalf("%+v %v", got, err)
	}
}
