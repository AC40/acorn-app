package agents

import (
	"context"
	"slices"
	"testing"
	"time"
)

func TestClaudeBotsGetNoAccountConnections(t *testing.T) {
	for on, want := range map[bool]string{false: "false", true: "true"} {
		s, err := NewService(Config{DataDir: t.TempDir(), RegistryURL: "-", AgentHome: t.TempDir(), ClaudeAIConnections: on})
		if err != nil {
			t.Fatal(err)
		}
		opts, err := s.runtimeOptions(t.Context(), claudeAgent, &install{ID: claudeAgent}, t.TempDir(), nil, false)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Contains(opts.Command.Env, "ENABLE_CLAUDEAI_MCP_SERVERS="+want) {
			t.Errorf("allowed %v: not %s in the environment of a bot", on, want)
		}
	}
}

func TestCodexBotsGetNoAccountAppsAndKeepNoMemoryOfTheirOwn(t *testing.T) {
	for own, want := range map[string]string{
		"":                               `{"features":{"apps":false,"memories":false}}`,
		`{"model":"m"}`:                  `{"features":{"apps":false,"memories":false},"model":"m"}`,
		`{"features":{"x":true}}`:        `{"features":{"apps":false,"memories":false,"x":true}}`,
		`{"features":{"apps":true}}`:     `{"features":{"apps":true,"memories":false}}`,
		`{"features":{"memories":true}}`: `{"features":{"apps":false,"memories":true}}`,
		`{"features.apps":true}`:         `{"features.apps":true,"features.memories":false}`,
		`{"features.memories":true}`:     `{"features.apps":false,"features.memories":true}`,
		`null`:                           `{"features":{"apps":false,"memories":false}}`,
		`{broken`:                        `{broken`,
	} {
		if got := codexConfig(own); got != want {
			t.Errorf("%q gives %s", own, got)
		}
	}
}

func TestClaudeBotsKeepNoMemoryOfTheirOwn(t *testing.T) {
	s, err := NewService(Config{DataDir: t.TempDir(), RegistryURL: "-", AgentHome: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	opts, err := s.runtimeOptions(t.Context(), claudeAgent, &install{ID: claudeAgent}, t.TempDir(), nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(opts.Command.Env, "CLAUDE_CODE_DISABLE_AUTO_MEMORY=1") {
		t.Error("Claude Code keeps notes in its own memory folder, which the user cannot see or forget in Acorn")
	}
}

func TestCodexHookConfig(t *testing.T) {
	cmd := codexHookCommand("/data/it's/acorn")
	if cmd != `'/data/it'\''s/acorn' hook codex || exit 2` {
		t.Fatal(cmd)
	}
	got := withCodexHook(`{"model":"m","hooks":{"PreToolUse":[{"matcher":"Bash"}],"state":{"mine":{"trusted_hash":"a"}}}}`, "C", map[string]any{"k": map[string]any{"trusted_hash": "h"}})
	want := `{"hooks":{"PreToolUse":[{"hooks":[{"command":"C","timeout":2592000,"type":"command"}],"matcher":""},{"matcher":"Bash"}],"state":{"k":{"trusted_hash":"h"},"mine":{"trusted_hash":"a"}}},"model":"m"}`
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	if got := withCodexHook("{broken", "C", nil); got != "{broken" {
		t.Fatal(got)
	}
}

func TestCodexHookEndsWithTheCall(t *testing.T) {
	s, err := NewService(Config{DataDir: t.TempDir(), RegistryURL: "-", AgentHome: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	if st := s.codexHookState(ctx, &install{ID: "codex-acp", Command: program(t, "sleep 60\n")}, "{}", "hook"); st != nil {
		t.Error("a hook without an answer:", st)
	}
	if d := time.Since(start); d > 10*time.Second {
		t.Errorf("waited %v", d)
	}
}
