package agents

import (
	"strings"
	"testing"

	"acorn/internal/domain"
)

func TestBrainHosts(t *testing.T) {
	for id, hosts := range brainHosts {
		for _, h := range append(hosts, sideHosts...) {
			if got, err := domain.CleanSite(h); err != nil || got != h {
				t.Errorf("%s: %q is not in the form of a list: %v", id, h, err)
			}
			if domain.SiteMatch(hosts, h) && domain.SiteMatch(sideHosts, h) {
				t.Errorf("%s: %q is needed and blocked", id, h)
			}
		}
	}
	if _, ok := BrainHosts("someone-else"); ok {
		t.Error("unknown agent is known")
	}
}

// The search of Codex runs at OpenAI: a limited bot would read any website
// through it.
func TestCodexSearchIsOffWithLimitedInternet(t *testing.T) {
	env := func(id, config string, limited bool) (string, error) {
		s, err := NewService(Config{DataDir: t.TempDir(), RegistryURL: "-", AgentHome: t.TempDir(), CodexConfig: config})
		if err != nil {
			t.Fatal(err)
		}
		opts, err := s.runtimeOptions(t.Context(), id, &install{ID: id}, t.TempDir(), nil, limited)
		return strings.Join(opts.Command.Env, "\n"), err
	}
	got, err := env("codex-acp", `{"model":"x"}`, true)
	if err != nil || !strings.Contains(got, `"web_search":"disabled"`) || !strings.Contains(got, `"model":"x"`) {
		t.Error("limited:", got, err)
	}
	if got, err := env("codex-acp", `{"model":"x"}`, false); err != nil || strings.Contains(got, "web_search") {
		t.Error("not limited:", got, err)
	}
	if _, err := env("codex-acp", "{broken", true); err == nil {
		t.Error("a bot starts although its search is still on")
	}
	if got, err := env(claudeAgent, "", true); err != nil || !strings.Contains(got, "MARKETPLACE_AUTOINSTALL=1") {
		t.Error("Claude Code:", got, err)
	}
}
