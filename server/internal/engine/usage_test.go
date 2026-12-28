package engine_test

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/engine/fakeruntime"
	"acorn/internal/runtime"
	"acorn/internal/usage"
)

type usageRec struct {
	mu  sync.Mutex
	evs []usage.Event
}

func (u *usageRec) Record(ctx context.Context, ev usage.Event) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.evs = append(u.evs, ev)
}

func (u *usageRec) all() []usage.Event {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]usage.Event(nil), u.evs...)
}

func TestTurnUsageRecorded(t *testing.T) {
	t.Parallel()
	rec := &usageRec{}
	var fail atomic.Bool
	script := func(ctx context.Context, r *fakeruntime.Runtime, req runtime.PromptRequest) (runtime.TurnResult, error) {
		h := r.Host()
		h.Emit(runtime.Usage{InputTokensWithCache: 100, CacheReadTokens: 60, OutputTokens: 10, Model: "real-model"})
		h.Emit(runtime.Usage{InputTokensWithCache: 50, OutputTokens: 5, CostUSD: 0.25, CostKnown: true, CostSource: "agent"})
		if fail.Load() {
			return runtime.TurnResult{}, errors.New("boom")
		}
		r.Say("done")
		return runtime.TurnResult{StopReason: runtime.StopEndTurn}, nil
	}
	e := newEnvWith(t, script, nil, func(dir string, d *engine.Deps) { d.Usage = rec })
	e.fake.SummaryText = "SUMMARY"
	e.fake.SummaryUsage = &runtime.Usage{InputTokensWithCache: 7, OutputTokens: 3}
	b := e.bot("ada", domain.BotPermissions{})
	if _, err := e.eng.SendUserMessage(e.ctx, b.ID, engine.MessageInput{Text: "hi"}); err != nil {
		t.Fatal(err)
	}
	e.waitFor("usage", func() bool { return len(rec.all()) == 1 && e.idle(b) })
	ev := rec.all()[0]
	u := ev.Usage
	if ev.BotID != b.ID || ev.BotName != "Ada" || ev.TurnID == "" || ev.Brain.AgentID != "fake" ||
		u.InputTokensWithCache != 150 || u.CacheReadTokens != 60 || u.OutputTokens != 15 || !u.CostKnown || u.CostUSD != 0.25 || u.Model != "real-model" {
		t.Fatalf("event = %+v", ev)
	}
	var sum domain.TurnSummaryData
	for _, it := range e.items(b) {
		if it.Kind == domain.KindTurnSummary {
			_ = json.Unmarshal(it.Data, &sum)
		}
	}
	if sum.Usage == nil || sum.Usage.InputTokens != 150 || sum.Usage.OutputTokens != 15 {
		t.Fatalf("summary usage = %+v", sum.Usage)
	}

	fail.Store(true)
	if _, err := e.eng.SendUserMessage(e.ctx, b.ID, engine.MessageInput{Text: "again"}); err != nil {
		t.Fatal(err)
	}
	e.waitFor("usage of failed turn", func() bool { return len(rec.all()) == 2 })

	e.waitFor("idle", func() bool { st := e.eng.StatusOf(b); return st.CurrentTurnID == nil })
	fail.Store(false)
	if _, err := e.eng.SendUserMessage(e.ctx, b.ID, engine.MessageInput{Text: "warm up"}); err != nil {
		t.Fatal(err)
	}
	e.waitFor("third turn", func() bool { return len(rec.all()) == 3 && e.idle(b) })
	if _, err := e.eng.SwitchBrain(e.ctx, b.ID, domain.Brain{Kind: "api", Provider: "other", Model: "x"}); err != nil {
		t.Fatal(err)
	}
	e.waitFor("summary usage", func() bool {
		for _, ev := range rec.all() {
			if ev.Usage.Source == "summary" {
				return ev.Brain.AgentID == "fake" && ev.TurnID == "" && ev.Usage.InputTokensWithCache == 7
			}
		}
		return false
	})
}

func TestSessionCostIsNotBookedAgain(t *testing.T) {
	t.Parallel()
	rec := &usageRec{}
	total := 0.0
	script := func(ctx context.Context, r *fakeruntime.Runtime, req runtime.PromptRequest) (runtime.TurnResult, error) {
		total += 0.10
		base := r.Config().CostSoFar
		if len(r.Prompts()) > 1 {
			base = total - 0.10
		}
		r.Host().Emit(runtime.Usage{InputTokensWithCache: 10, CostUSD: total - base, CostKnown: true, CostSource: "agent", SessionCostUSD: total})
		r.Say("ok")
		return runtime.TurnResult{StopReason: runtime.StopEndTurn}, nil
	}
	e := newEnvWith(t, script, nil, func(dir string, d *engine.Deps) { d.Usage = rec })
	e.fake.Resume = true
	b := e.bot("ada", domain.BotPermissions{})
	for n := 1; n <= 4; n++ {
		b.Instructions = []string{"", "a", "a", "b"}[n-1]
		if err := e.store.UpdateBot(e.ctx, b.ID, func(x *domain.Bot) error { *x = b; return nil }); err != nil {
			t.Fatal(err)
		}
		e.send(b, engine.MessageInput{Text: "hi"})
		e.waitFor("turn", func() bool { return len(rec.all()) == n && e.idle(b) })
	}
	if len(e.fake.Runtimes()) < 3 {
		t.Fatal("the session was not opened again")
	}
	sum := 0.0
	for _, ev := range rec.all() {
		sum += ev.Usage.CostUSD
	}
	if d := sum - total; d > 1e-9 || d < -1e-9 {
		t.Fatalf("booked %.2f, the session cost %.2f", sum, total)
	}
}
