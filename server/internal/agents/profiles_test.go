package agents

import "testing"

// Bots share the operator's sign-in, but not the connections of that account.
func TestClaudeBotsGetNoAccountConnections(t *testing.T) {
	if v := profiles["claude-acp"].Env["ENABLE_CLAUDEAI_MCP_SERVERS"]; v != "false" {
		t.Fatalf("bots start with ENABLE_CLAUDEAI_MCP_SERVERS=%q", v)
	}
	for in, want := range map[string]string{"": "false", "0": "false", "false": "false", "odd": "false", "true": "true", "1": "true"} {
		t.Setenv("ENABLE_CLAUDEAI_MCP_SERVERS", in)
		if got := claudeAIConnections(); got != want {
			t.Errorf("%q gives %q", in, got)
		}
	}
}

func TestCodexBotsGetNoAccountApps(t *testing.T) {
	for own, want := range map[string]string{
		"":                           `{"features":{"apps":false}}`,
		`{"model":"m"}`:              `{"features":{"apps":false},"model":"m"}`,
		`{"features":{"x":true}}`:    `{"features":{"apps":false,"x":true}}`,
		`{"features":{"apps":true}}`: `{"features":{"apps":true}}`,
		`{"features.apps":true}`:     `{"features.apps":true}`,
		`null`:                       `{"features":{"apps":false}}`,
		`{broken`:                    `{broken`,
	} {
		if got := codexConfig(own); got != want {
			t.Errorf("%q gives %s", own, got)
		}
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
