package app

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"

	"acorn/internal/api"
	"acorn/internal/doctor"
	"acorn/internal/domain"
)

type fakeAgents struct {
	api.AgentService
	list []domain.AgentInfo
}

func (f fakeAgents) List(context.Context) []domain.AgentInfo { return f.list }

type fakeKeys struct {
	api.ProviderService
	list  []domain.ProviderInfo
	asked *[]string
	mu    *sync.Mutex
}

func (f fakeKeys) List(context.Context) ([]domain.ProviderInfo, error) { return f.list, nil }

func (f fakeKeys) Models(_ context.Context, id string) ([]domain.ModelInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	*f.asked = append(*f.asked, id)
	return nil, nil
}

func TestBrainCheck(t *testing.T) {
	ready := domain.AgentInfo{Name: "Claude Code", Installed: true, Ready: true, Auth: "ok"}
	out := domain.AgentInfo{Name: "Codex", Installed: true, Auth: "required"}
	known := domain.AgentInfo{Name: "Gemini", Auth: "required"}
	voice := domain.ProviderInfo{Name: "ElevenLabs", Kind: domain.ProviderElevenLabs, Configured: true}
	refused := "The provider rejected the API key: invalid x-api-key"
	gateway := domain.ProviderInfo{ID: "gateway", Name: "Gateway", Kind: domain.ProviderAnthropicCompatible, Configured: true}
	wrongKey := domain.ProviderInfo{ID: "wrong-key", Name: "Wrong key", Kind: domain.ProviderAnthropicCompatible, Configured: true, LastError: &refused}
	local := domain.ProviderInfo{ID: "local", Name: "Local", Kind: domain.ProviderOpenAICompatible, Configured: true}
	for _, c := range []struct {
		agents []domain.AgentInfo
		keys   []domain.ProviderInfo
		state  doctor.State
		says   string
	}{
		{nil, []domain.ProviderInfo{gateway}, doctor.OK, "Ready: Gateway"},
		{nil, []domain.ProviderInfo{gateway, local, wrongKey}, doctor.Warn, "Ready: Gateway, Local; not working: Wrong key (The provider rejected the API key: invalid x-api-key)"},
		{nil, []domain.ProviderInfo{wrongKey}, doctor.Fail, "not working: Wrong key"},
		{nil, []domain.ProviderInfo{voice}, doctor.Fail, "No agent"},
		{[]domain.AgentInfo{ready, known}, nil, doctor.OK, "Claude Code"},
		{[]domain.AgentInfo{ready, out}, nil, doctor.Warn, "sign-in required: Codex"},
		{[]domain.AgentInfo{out}, nil, doctor.Fail, "Codex"},
		{nil, []domain.ProviderInfo{{Name: "OpenRouter", Kind: "openrouter", Configured: true}}, doctor.OK, "OpenRouter"},
	} {
		var asked []string
		got := brainCheck(t.Context(), fakeAgents{list: c.agents}, fakeKeys{list: c.keys, asked: &asked, mu: &sync.Mutex{}})
		if got.State != c.state || !strings.Contains(got.Message, c.says) || (got.State != doctor.OK) != (got.Page == doctor.PageAgents) {
			t.Errorf("%+v %+v: %+v", c.agents, c.keys, got)
		}
		var endpoints []string
		for _, p := range c.keys {
			if domain.OwnEndpoint(p.Kind) {
				endpoints = append(endpoints, p.ID)
			}
		}
		if slices.Sort(asked); !slices.Equal(asked, endpoints) {
			t.Errorf("the doctor asked %q for their models, want %q", asked, endpoints)
		}
	}
}

func TestSandboxCheck(t *testing.T) {
	if c := sandboxCheck(true, false, "", "linux"); c.State != doctor.OK {
		t.Errorf("%+v", c)
	}
	if c := sandboxCheck(false, true, "bubblewrap (bwrap) is not installed; install it", "linux"); c.State != doctor.Warn || c.Command == "" {
		t.Errorf("%+v", c)
	}
	if c := sandboxCheck(false, false, "turned off (ACORN_SANDBOX=off)", "linux"); c.State != doctor.Warn || c.Command != "" {
		t.Errorf("%+v", c)
	}
	if c := sandboxCheck(false, false, "x", "freebsd"); c.State != doctor.Warn || strings.Contains(c.Message, "x:") {
		t.Errorf("%+v", c)
	}
	if c := sandboxCheck(false, false, "x", "darwin"); c.State != doctor.Warn || !strings.Contains(c.Message, "x") {
		t.Errorf("%+v", c)
	}
}
