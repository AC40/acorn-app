package api_test

import (
	"context"
	"sync/atomic"
	"testing"

	"acorn/internal/domain"
)

// An agent can take a minute to tell its models. The picker shows what is
// known at once, and the agent is asked one time, not on every look.
func TestBrainsDoNotWaitForAnAgent(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	var asked atomic.Int32
	started, stop := make(chan struct{}, 8), make(chan struct{})
	defer close(stop)
	h.app.API.Agents = &fakeAgents{
		list: []domain.AgentInfo{{ID: "quick", Ready: true, Models: []domain.ModelInfo{{ID: "m1"}}}, {ID: "slow", Ready: true}, {ID: "signed-out"}},
		models: func(id string) ([]domain.ModelInfo, error) {
			asked.Add(1)
			started <- struct{}{}
			<-stop
			return nil, nil
		},
	}
	for range 2 {
		var got domain.BrainsResponse
		h.do("GET", "/api/brains", nil, 200, &got)
		if len(got.Agents) != 2 || len(got.Agents[0].Models) != 1 || got.Agents[1].Models == nil {
			t.Fatalf("agents %+v", got.Agents)
		}
	}
	<-started
	if n := asked.Load(); n != 1 {
		t.Fatalf("asked %d times", n)
	}
}

// silentProviders do not know their models before they are asked.
type silentProviders struct {
	storeProviders
	ask func() []domain.ModelInfo
}

func (p silentProviders) List(context.Context) ([]domain.ProviderInfo, error) {
	return []domain.ProviderInfo{{ID: "openai", Kind: domain.ProviderOpenAI, Configured: true}}, nil
}

func (p silentProviders) Models(context.Context, string) ([]domain.ModelInfo, error) {
	return p.ask(), nil
}

// An agent that tells its models while a provider is asked has them in the
// answer: the event about them came before it, so an older list would win.
func TestBrainsHaveWhatAnAgentToldMeanwhile(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	agents := &fakeAgents{
		list:   []domain.AgentInfo{{ID: "slow", Ready: true}},
		models: func(string) ([]domain.ModelInfo, error) { return nil, nil },
	}
	h.app.API.Agents = agents
	h.app.API.Providers = silentProviders{ask: func() []domain.ModelInfo {
		agents.list = []domain.AgentInfo{{ID: "slow", Ready: true, Models: []domain.ModelInfo{{ID: "m1"}}}}
		return []domain.ModelInfo{{ID: "p1"}}
	}}
	var got domain.BrainsResponse
	h.do("GET", "/api/brains", nil, 200, &got)
	if len(got.Agents) != 1 || len(got.Agents[0].Models) != 1 || len(got.Providers) != 1 || len(got.Providers[0].Models) != 1 {
		t.Fatalf("%+v", got)
	}
}
