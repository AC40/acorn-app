package engine_test

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/engine/fakeruntime"
	"acorn/internal/runtime"
)

var otherBrain = domain.Brain{Kind: "api", Provider: "other", Model: "o1"}

func handoffs(t *testing.T, items []domain.Item) (modes []string, data []domain.HandoffData) {
	for _, it := range items {
		if it.Kind == domain.KindHandoff {
			d := decodeData[domain.HandoffData](t, it)
			modes, data = append(modes, d.Mode), append(data, d)
		}
	}
	return
}

func TestFallbackTakesOverAndGoesBack(t *testing.T) {
	t.Parallel()
	var limited, later atomic.Bool
	reset := time.Now().Add(time.Hour)
	var fakeTurns atomic.Int32
	s := newSrv(t, func(ctx context.Context, r *fakeruntime.Runtime, req runtime.PromptRequest) (runtime.TurnResult, error) {
		fakeTurns.Add(1)
		if limited.Load() {
			r.Host().Emit(runtime.ToolCall{ID: "1", Title: "Send mail to Bob", Kind: "mcp", Server: "mail", Tool: "send_mail", Status: "completed", Output: "sent"})
			return runtime.TurnResult{}, quotaError(reset)
		}
		return fakeruntime.Echo(ctx, r, req)
	}, func(cfg *engine.Config) {
		cfg.Now = func() time.Time {
			if later.Load() {
				return reset.Add(time.Second)
			}
			return time.Now()
		}
	})
	b := s.bot("ada", domain.BotPermissions{})
	b.Fallback = &domain.Fallback{Mode: domain.FallbackOwn, Brain: &otherBrain}
	if err := s.store.UpdateBot(s.ctx, b.ID, func(x *domain.Bot) error { *x = b; return nil }); err != nil {
		t.Fatal(err)
	}
	s.talk(b, "warm up")
	limited.Store(true)
	s.talk(b, "first task")
	items := s.items(b)
	if count(items, domain.KindError) != 0 {
		t.Fatal("an error although the fallback took over")
	}
	modes, data := handoffs(t, items)
	if len(modes) != 1 || modes[0] != domain.HandoffFallback || !data[0].Paid || data[0].Until == nil || data[0].Cause != domain.CauseLimit {
		t.Fatalf("%v %+v", modes, data)
	}
	p := fakeruntime.PromptText(s.other.Last().Prompts()[0])
	if !strings.Contains(p, "Send mail to Bob: completed") || !strings.Contains(p, "first task") {
		t.Fatalf("fallback prompt:\n%s", p)
	}
	if sum := decodeData[domain.TurnSummaryData](t, s.last(b, domain.KindTurnSummary)); sum.Brain.Provider != "other" {
		t.Fatalf("summary names %+v", sum.Brain)
	}
	got, _ := s.store.Bot(s.ctx, b.ID)
	s.eng.Decorate(&got)
	if got.FallbackNow == nil || got.Brain.AgentID != "fake" {
		t.Fatalf("bot %+v", got.FallbackNow)
	}
	// While the limit lasts, the own brain is not asked and nothing is written again.
	s.say(b, "second task")
	s.waitFor("second", func() bool { return count(s.items(b), domain.KindTurnSummary) == 3 && s.idle(b) })
	if m, _ := handoffs(t, s.items(b)); len(m) != 1 || fakeTurns.Load() != 2 {
		t.Fatalf("%v, own brain asked %d times", m, fakeTurns.Load())
	}
	limited.Store(false)
	later.Store(true)
	s.say(b, "third task")
	s.waitFor("third", func() bool { return count(s.items(b), domain.KindTurnSummary) == 4 && s.idle(b) })
	if m, _ := handoffs(t, s.items(b)); len(m) != 2 || m[1] != domain.HandoffFallbackEnd {
		t.Fatalf("%v", m)
	}
	ps := s.fake.Last().Prompts()
	back := fakeruntime.PromptText(ps[len(ps)-1])
	if !strings.Contains(back, "another brain answered as you") || !strings.Contains(back, "second task") || !strings.Contains(back, "third task") {
		t.Fatalf("own brain missed what was said:\n%s", back)
	}
	got, _ = s.store.Bot(s.ctx, b.ID)
	s.eng.Decorate(&got)
	if got.FallbackNow != nil {
		t.Fatal("still on the fallback")
	}
}

func TestNoFallbackUnlessChosenAndReady(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		fb      *domain.Fallback
		server  *domain.Brain
		ready   bool
		used    bool
		hintHas string
	}{
		"none chosen":     {nil, nil, true, false, ""},
		"server default":  {nil, &otherBrain, true, true, ""},
		"off for the bot": {&domain.Fallback{Mode: domain.FallbackOff}, &otherBrain, true, false, ""},
		"not set up":      {nil, &otherBrain, false, false, "not set up"},
	} {
		t.Run(name, func(t *testing.T) {
			s := newSrv(t, func(ctx context.Context, r *fakeruntime.Runtime, req runtime.PromptRequest) (runtime.TurnResult, error) {
				return runtime.TurnResult{}, quotaError(time.Time{})
			}, func(cfg *engine.Config) {
				cfg.BrainReady = func(context.Context, domain.Brain) bool { return c.ready }
			})
			_ = s.eng.SetTurnSettings(s.ctx, domain.TurnSettings{Fallback: c.server})
			b := s.bot("ada", domain.BotPermissions{})
			b.Fallback = c.fb
			_ = s.store.UpdateBot(s.ctx, b.ID, func(x *domain.Bot) error { *x = b; return nil })
			s.say(b, "hi")
			s.waitFor("end", func() bool {
				return count(s.items(b), domain.KindTurnSummary)+count(s.items(b), domain.KindError) == 1
			})
			if used := len(s.other.Runtimes()) > 0; used != c.used {
				t.Fatalf("fallback used: %v", used)
			}
			if !c.used {
				if d := decodeData[domain.ErrorData](t, s.last(b, domain.KindError)); !strings.Contains(d.Hint, c.hintHas) {
					t.Fatalf("hint %q", d.Hint)
				}
			}
		})
	}
}

func TestSwitchByHandWhileOnFallback(t *testing.T) {
	t.Parallel()
	s := newSrv(t, func(ctx context.Context, r *fakeruntime.Runtime, req runtime.PromptRequest) (runtime.TurnResult, error) {
		return runtime.TurnResult{}, quotaError(time.Now().Add(time.Hour))
	}, nil)
	_ = s.eng.SetTurnSettings(s.ctx, domain.TurnSettings{Fallback: &otherBrain})
	b := s.bot("ada", domain.BotPermissions{})
	s.say(b, "one")
	s.waitFor("answer", func() bool { return count(s.items(b), domain.KindTurnSummary) == 1 && s.idle(b) })
	if _, err := s.eng.SwitchBrain(s.ctx, b.ID, otherBrain); err != nil {
		t.Fatal(err)
	}
	s.waitFor("switch", func() bool { m, _ := handoffs(t, s.items(b)); return len(m) == 2 })
	s.say(b, "two")
	s.waitFor("second", func() bool { return count(s.items(b), domain.KindTurnSummary) == 2 && s.idle(b) })
	if n := len(s.other.Runtimes()); n != 1 {
		t.Fatalf("the session of the fallback was not kept (%d)", n)
	}
	got, _ := s.store.Bot(s.ctx, b.ID)
	s.eng.Decorate(&got)
	if got.FallbackNow != nil {
		t.Fatal("still marked as fallback")
	}
}
