package app

import (
	"context"
	"strings"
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
	list []domain.ProviderInfo
}

func (f fakeKeys) List(context.Context) ([]domain.ProviderInfo, error) { return f.list, nil }

func TestBrainCheck(t *testing.T) {
	ready := domain.AgentInfo{Name: "Claude Code", Installed: true, Ready: true, Auth: "ok"}
	out := domain.AgentInfo{Name: "Codex", Installed: true, Auth: "required"}
	known := domain.AgentInfo{Name: "Gemini", Auth: "required"} // not installed
	voice := domain.ProviderInfo{Name: "ElevenLabs", Kind: domain.ProviderElevenLabs, Configured: true}
	for _, c := range []struct {
		agents []domain.AgentInfo
		keys   []domain.ProviderInfo
		state  doctor.State
		says   string
	}{
		{nil, []domain.ProviderInfo{voice}, doctor.Fail, "No agent"},
		{[]domain.AgentInfo{ready, known}, nil, doctor.OK, "Claude Code"},
		{[]domain.AgentInfo{ready, out}, nil, doctor.Warn, "sign-in required: Codex"},
		{[]domain.AgentInfo{out}, nil, doctor.Fail, "Codex"},
		{nil, []domain.ProviderInfo{{Name: "OpenRouter", Kind: "openrouter", Configured: true}}, doctor.OK, "OpenRouter"},
	} {
		got := brainCheck(t.Context(), fakeAgents{list: c.agents}, fakeKeys{list: c.keys})
		if got.State != c.state || !strings.Contains(got.Message, c.says) || (got.State != doctor.OK) != (got.Page == doctor.PageAgents) {
			t.Errorf("%+v %+v: %+v", c.agents, c.keys, got)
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
