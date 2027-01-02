package engine_test

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"acorn/internal/acp"
	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/engine/fakeruntime"
	"acorn/internal/native"
	"acorn/internal/runtime"
)

type neverOpens struct {
	*fakeruntime.Runtime
	err error
}

func (n neverOpens) Open(context.Context, runtime.SessionConfig, runtime.Host) (string, bool, error) {
	return "", false, n.err
}

type brokenAgent struct{ err error }

func (brokenAgent) Supports(b runtime.Brain) bool { return b.AgentID == "broken" }
func (f brokenAgent) New(b runtime.Brain) (runtime.Runtime, error) {
	return neverOpens{&fakeruntime.Runtime{}, f.err}, nil
}

func TestFallbackTakesOverWhenTheAgentDoesNotStart(t *testing.T) {
	t.Parallel()
	for name, err := range map[string]error{
		"no answer in time":  errors.New("session/new: agent did not answer session/new in time"),
		"ends at once":       &acp.ProcessError{Status: "exit status 1", Stderr: "cannot load"},
		"cannot be executed": errors.New("could not start agent /agents/x: permission denied"),
		"internal error":     &acp.RPCError{Code: -32603, Message: "Internal error"},
	} {
		for path, start := range quotaPaths {
			t.Run(name+"/"+path, func(t *testing.T) {
				t.Parallel()
				q := &quotaSrv{}
				q.srv = newSrv(t, nil, func(c *engine.Config) { c.Factories = append(c.Factories, brokenAgent{err}) })
				loop, end := context.WithCancel(q.ctx)
				done := make(chan struct{})
				go func() { defer close(done); q.routines.Run(loop, domain.Now()) }()
				t.Cleanup(func() { end(); <-done })
				q.ada = q.useBrain(q.bot("ada", domain.BotPermissions{}), domain.Brain{Kind: "acp", AgentID: "broken"},
					&domain.Fallback{Mode: domain.FallbackOwn, Brain: &otherBrain})
				p := start(q)
				q.waitEnd(p, 1, 0)
				if modes, data := handoffs(t, q.items(q.at(p))); len(modes) != 1 || modes[0] != domain.HandoffFallback || data[0].Cause != domain.CauseDown {
					t.Errorf("handoffs %v %+v", modes, data)
				}
			})
		}
	}
}

func TestFallbackTakesOverInTheMiddleOfATurn(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		err   error
		cause string
	}{
		"the agent ends":        {&acp.ProcessError{Status: "signal: killed"}, domain.CauseDown},
		"the connection closes": {acp.ErrClosed, domain.CauseDown},
		"the model is gone":     {&native.APIError{Status: 404, Message: "no such model"}, domain.CauseModel},
		"the provider is down":  {&native.APIError{Status: 503, Message: "try later"}, domain.CauseDown},
		"the key is refused":    {&native.APIError{Status: 401, Message: "bad key"}, domain.CauseKey},
		"too many requests":     {&native.APIError{Status: 429, Message: "slow down"}, domain.CauseDown},
		"the sign-in is over":   {&runtime.Problem{Code: "agent_auth_required", Message: "signed out"}, domain.CauseSignedOut},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newSrv(t, func(context.Context, *fakeruntime.Runtime, runtime.PromptRequest) (runtime.TurnResult, error) {
				return runtime.TurnResult{}, c.err
			}, nil)
			_ = s.eng.SetTurnSettings(s.ctx, domain.TurnSettings{Fallback: &otherBrain})
			b := s.bot("ada", domain.BotPermissions{})
			s.say(b, "hi")
			s.waitFor("the end", func() bool {
				return count(s.items(b), domain.KindTurnSummary)+count(s.items(b), domain.KindError) == 1
			})
			if _, data := handoffs(t, s.items(b)); len(data) != 1 || data[0].Cause != c.cause {
				t.Errorf("handoffs %+v, want one with cause %s", data, c.cause)
			}
		})
	}
}

func TestAnErrorOfTheRequestLeavesTheBrainAlone(t *testing.T) {
	t.Parallel()
	s := newSrv(t, func(context.Context, *fakeruntime.Runtime, runtime.PromptRequest) (runtime.TurnResult, error) {
		return runtime.TurnResult{}, &native.APIError{Status: 400, Message: "this picture is too large"}
	}, nil)
	_ = s.eng.SetTurnSettings(s.ctx, domain.TurnSettings{Fallback: &otherBrain})
	b := s.bot("ada", domain.BotPermissions{})
	s.say(b, "hi")
	s.waitFor("the error", func() bool { return count(s.items(b), domain.KindError) == 1 })
	if len(s.other.Runtimes()) != 0 {
		t.Error("the fallback took over")
	}
}

type opensForOthers struct {
	*fakeruntime.Runtime
	broken string
}

func (o opensForOthers) Open(ctx context.Context, cfg runtime.SessionConfig, host runtime.Host) (string, bool, error) {
	if cfg.BotHandle == o.broken {
		return "", false, errors.New("could not start agent /agents/x: connection refused")
	}
	return o.Runtime.Open(ctx, cfg, host)
}

type agentBrokenFor struct {
	*fakeruntime.Factory
	handle string
}

func (f agentBrokenFor) New(b runtime.Brain) (runtime.Runtime, error) {
	rt, err := f.Factory.New(b)
	if err != nil {
		return nil, err
	}
	return opensForOthers{rt.(*fakeruntime.Runtime), f.handle}, nil
}

func TestOnlyAFailureOfTheProviderMovesTheOtherBots(t *testing.T) {
	t.Parallel()
	shared := domain.Brain{Kind: "acp", AgentID: "shared", Model: "m1"}
	for name, c := range map[string]struct {
		broken   string
		err      error
		beaMoves bool
	}{
		"the agent ends":              {"", &acp.ProcessError{Status: "signal: killed", Stderr: "read: connection reset"}, false},
		"the connection to it closes": {"", acp.ErrClosed, false},
		"the agent does not start":    {"ada", nil, false},
		"the provider is down":        {"", &native.APIError{Status: 503, Message: "try later"}, true},
		"the limit is reached":        {"", quotaError(time.Now().Add(time.Hour)), true},
		"the model is gone":           {"", &native.APIError{Status: 404, Message: "no such model"}, true},
		"nobody is signed in":         {"", &runtime.Problem{Code: "agent_auth_required", Message: "signed out"}, true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var asked atomic.Int32
			agent := &fakeruntime.Factory{Kind: "acp", AgentID: "shared", Script: func(ctx context.Context, r *fakeruntime.Runtime, req runtime.PromptRequest) (runtime.TurnResult, error) {
				asked.Add(1)
				if strings.Contains(fakeruntime.PromptText(req), "ada works") {
					return runtime.TurnResult{}, c.err
				}
				return fakeruntime.Echo(ctx, r, req)
			}}
			s := newSrv(t, nil, func(cfg *engine.Config) { cfg.Factories = append(cfg.Factories, agentBrokenFor{agent, c.broken}) })
			own := &domain.Fallback{Mode: domain.FallbackOwn, Brain: &otherBrain}
			ada, bea := s.useBrain(s.bot("ada", domain.BotPermissions{}), shared, own), s.useBrain(s.bot("bea", domain.BotPermissions{}), shared, own)
			answers := func(b domain.Bot, n int) {
				s.waitFor("the answer", func() bool { return count(s.items(b), domain.KindTurnSummary) == n && s.idle(b) })
			}
			moved := func(b domain.Bot) bool {
				got, err := s.store.Bot(s.ctx, b.ID)
				if err != nil {
					t.Fatal(err)
				}
				s.eng.Decorate(&got)
				return got.FallbackNow != nil
			}
			s.say(ada, "ada works")
			answers(ada, 1)
			before := asked.Load()
			s.say(ada, "ada works again")
			answers(ada, 2)
			if !moved(ada) || asked.Load() != before {
				t.Errorf("ada moved: %v; her own brain was asked again %d times", moved(ada), asked.Load()-before)
			}
			s.say(bea, "bea works")
			answers(bea, 1)
			if moved(bea) != c.beaMoves || (asked.Load() == before) != c.beaMoves {
				t.Errorf("bea moved: %v, want %v", moved(bea), c.beaMoves)
			}
		})
	}
}
