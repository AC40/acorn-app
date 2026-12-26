package engine_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/engine/fakeruntime"
	"acorn/internal/runtime"
	"acorn/internal/usage"
)

// purse is a spending limit for the tests.
type purse struct{ over, fallback atomic.Bool }

func (p *purse) MaySpend(context.Context, string, float64) error {
	if p.over.Load() {
		return &usage.OverLimit{LimitUSD: 10, SpentUSD: 11, ResetsAt: time.Now().Add(240 * time.Hour)}
	}
	return nil
}
func (p *purse) UsesFallback(context.Context, string) bool { return p.fallback.Load() }
func (p *purse) Counted(b domain.Brain) bool               { return b.Kind == runtime.BrainAPI }

// paid is what s.other runs.
var paid = domain.Brain{Kind: "api", Provider: "other", Model: "claude-opus-5-6"}

// spendingSrv has a bot on an API key with fallback fb (nil: the subscription
// s.fake).
func spendingSrv(t *testing.T, fb *domain.Brain) (*srv, *purse, domain.Bot) {
	t.Helper()
	s := newSrv(t, fakeruntime.Echo, nil)
	b := s.bot("ada", domain.BotPermissions{})
	if fb == nil {
		plan := b.Brain
		fb = &plan
	}
	return s, s.purse, s.useBrain(b, paid, &domain.Fallback{Mode: domain.FallbackOwn, Brain: fb})
}

func (s *srv) useBrain(b domain.Bot, brain domain.Brain, fb *domain.Fallback) domain.Bot {
	s.t.Helper()
	b.Brain, b.Fallback = brain, fb
	if err := s.store.UpdateBot(s.ctx, b.ID, func(x *domain.Bot) error { x.Brain, x.Fallback = brain, fb; return nil }); err != nil {
		s.t.Fatal(err)
	}
	return b
}

// stopped sends a message that a limit stops.
func (s *srv) stopped(b domain.Bot, n int) (domain.Item, domain.Recovery) {
	s.t.Helper()
	s.say(b, "do it")
	s.waitFor("the stop", func() bool { return count(s.items(b), domain.KindError) == n })
	it := s.last(b, domain.KindError)
	return it, recovery(s.t, it)
}

func TestSpendingLimitStopsTurnsUntilRaised(t *testing.T) {
	s, p, b := spendingSrv(t, nil)
	s.talk(b, "warm up")
	asked := len(s.other.Last().Prompts())
	p.over.Store(true)
	it, r := s.stopped(b, 1)
	if r.Cause != domain.CauseSpending || !r.CanRetry || r.Spending == nil || r.Spending.LimitUSD != 10 || r.Spending.SpentUSD != 11 || r.Spending.ForAll ||
		r.Spending.Fallback == nil || r.Spending.Fallback.AgentID != "fake" {
		t.Fatalf("%+v %+v", r, r.Spending)
	}
	if d := decodeData[domain.ErrorData](t, it); d.Code != "spending_limit" || !strings.Contains(*it.Text, "$10") {
		t.Errorf("%+v %q", d, *it.Text)
	}
	if n := len(s.other.Last().Prompts()); n != asked || len(s.fake.Runtimes()) != 0 {
		t.Fatalf("the model was asked: %d prompts, had %d; %d on the subscription", n, asked, len(s.fake.Runtimes()))
	}
	// Raised: the same brain goes on at once.
	p.over.Store(false)
	if _, err := s.eng.RetryTurn(s.ctx, it.ID); err != nil {
		t.Fatal(err)
	}
	s.waitFor("the answer", func() bool { return count(s.items(b), domain.KindTurnSummary) == 2 && s.idle(b) })
	if len(s.fake.Runtimes()) != 0 {
		t.Error("the subscription answered")
	}
}

func TestSpendingFallbackTakesOverWhenChosen(t *testing.T) {
	s, p, b := spendingSrv(t, nil)
	p.over.Store(true)
	it, _ := s.stopped(b, 1)
	p.fallback.Store(true)
	if _, err := s.eng.RetryTurn(s.ctx, it.ID); err != nil {
		t.Fatal(err)
	}
	s.waitFor("the fallback", func() bool { return count(s.items(b), domain.KindTurnSummary) == 1 && s.idle(b) })
	_, data := handoffs(t, s.items(b))
	if len(data) != 1 || data[0].Cause != domain.CauseSpending || data[0].Paid || data[0].Until == nil || len(s.other.Runtimes()) != 0 {
		t.Fatalf("%+v", data)
	}
	// With a higher limit the bot is back on its own brain.
	p.over.Store(false)
	s.talk(b, "and now")
	if modes, _ := handoffs(t, s.items(b)); len(modes) != 2 || modes[1] != domain.HandoffFallbackEnd || len(s.other.Runtimes()) != 1 {
		t.Errorf("%v", modes)
	}
}

func TestSpendingNoPaidFallback(t *testing.T) {
	s, p, b := spendingSrv(t, &domain.Brain{Kind: "api", Provider: "other", Model: "claude-haiku-5-5"})
	p.over.Store(true)
	p.fallback.Store(true)
	if _, r := s.stopped(b, 1); r.Spending == nil || r.Spending.Fallback != nil || len(s.other.Runtimes()) != 0 {
		t.Errorf("%+v", r)
	}
}

func TestSpendingLeavesSubscriptionsAlone(t *testing.T) {
	s, p, b := spendingSrv(t, nil)
	b = s.useBrain(b, *b.Fallback.Brain, nil)
	p.over.Store(true)
	s.talk(b, "hello")
}

// Helpers that only make things nicer stop at the limit. The safety check
// goes on: a limit must not open what it guards, nor lock the bot up.
func TestSpendingHelpers(t *testing.T) {
	s, p, b := spendingSrv(t, nil)
	s.talk(b, "warm up")
	n := len(s.other.Runtimes())
	p.over.Store(true)
	if got, err := s.eng.SuggestNext(s.ctx, b, b.ThreadID); err != nil || got != (engine.Suggestion{}) {
		t.Errorf("suggestion %+v %v", got, err)
	}
	var over *usage.OverLimit
	if _, err := s.eng.AskBare(s.ctx, b.ID, "sys", "sum it up", "test"); !errors.As(err, &over) {
		t.Errorf("AskBare: %v", err)
	}
	if len(s.other.Runtimes()) != n {
		t.Error("a helper asked the model")
	}
	if answer, _, err := s.eng.AskReviewer(s.ctx, b.ID, "is this safe?"); err != nil || answer == "" {
		t.Errorf("the safety check stopped: %q %v", answer, err)
	}
}

// A run that a limit stops does not count as a failure of its routine: after
// some of them Acorn would pause a routine that has no fault.
func TestSpendingStopIsNoFaultOfTheRoutine(t *testing.T) {
	s, p, b := spendingSrv(t, nil)
	p.over.Store(true)
	rt, err := s.routines.Create(s.ctx, domain.RoutineInput{BotID: b.ID, Name: "News", Prompt: "Read the news", Enabled: true,
		Triggers: []domain.Trigger{{Type: domain.TriggerSchedule, Schedule: &domain.Schedule{Type: "interval", EverySeconds: 86400}}}}, "user")
	if err != nil {
		t.Fatal(err)
	}
	ts, err := s.store.RoutineTriggers(s.ctx, rt.ID)
	if err != nil || len(ts) != 1 {
		t.Fatal(ts, err)
	}
	ts[0].State.NextRunAt = domain.Ptr(domain.Now().Add(-time.Second))
	if err := s.store.SaveRoutineTriggers(s.ctx, rt.ID, ts, domain.Now()); err != nil {
		t.Fatal(err)
	}
	ctx, end := context.WithCancel(s.ctx)
	var loop sync.WaitGroup
	loop.Go(func() { s.routines.Run(ctx, time.Now()) })
	defer loop.Wait()
	defer end()
	s.waitFor("the run ends", func() bool {
		r, err := s.store.Routine(s.ctx, rt.ID)
		return err == nil && r.LastStatus != nil && *r.LastStatus == domain.RunError
	})
	ts, err = s.store.RoutineTriggers(s.ctx, rt.ID)
	if err != nil || ts[0].State.Failures != 0 {
		t.Errorf("%d failures, %v", ts[0].State.Failures, err)
	}
}
