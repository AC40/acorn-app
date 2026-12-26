package agents

import (
	"encoding/json"
	"fmt"
)

// brainHosts are the addresses an agent does not work without: its models and
// the renewal of its sign-in. They stay open to a bot whose internet is
// limited, for its commands too, so the list is as short as it can be: no
// updates, no telemetry, no plugins. From the documentation of the makers
// (code.claude.com/docs/en/network-config, Codex config reference, Gemini CLI
// source, docs.github.com/en/copilot/reference/copilot-allowlist-reference,
// cursor.com/docs/enterprise/network-configuration).
var brainHosts = map[string][]string{
	"claude-acp":         {"api.anthropic.com", "platform.claude.com"},
	"codex-acp":          {"api.openai.com", "auth.openai.com", "chatgpt.com"},
	"gemini":             {"cloudcode-pa.googleapis.com", "generativelanguage.googleapis.com", "oauth2.googleapis.com"},
	"github-copilot-cli": {"api.github.com", "githubcopilot.com"},
	"cursor":             {"cursor.sh"},
}

// BrainHosts returns them. ok is false for an agent Acorn does not know.
func BrainHosts(id string) (hosts []string, ok bool) {
	hosts, ok = brainHosts[id]
	return hosts, ok
}

// sideHosts are asked by the agents on the side: numbers for their makers and
// looking for updates. An agent works without them.
var sideHosts = []string{"datadoghq.com", "browser-intake-us5-datadoghq.com", "sentry.io", "statsig.com", "statsigapi.net",
	"featuregates.org", "downloads.claude.ai", "play.googleapis.com"}

// SideHosts returns them.
func SideHosts() []string { return sideHosts }

// limitEnv changes the environment of an agent for a bot with limited internet.
// The web search of Codex is off: it runs at OpenAI, where neither the sandbox
// nor an approval sees it. (The one of Claude Code asks first, see
// engine.siteStop.) Claude Code does not fetch its plugin market from
// github.com, which would ask the user for a website that no bot wanted
// (code.claude.com/docs/en/env-vars).
func limitEnv(id string, env map[string]string) error {
	switch id {
	case claudeAgent:
		env["CLAUDE_CODE_DISABLE_OFFICIAL_MARKETPLACE_AUTOINSTALL"] = "1"
	case "codex-acp":
		cfg := map[string]any{}
		if err := json.Unmarshal([]byte(env["CODEX_CONFIG"]), &cfg); err != nil {
			return fmt.Errorf("the web search of Codex cannot be turned off for this bot, because CODEX_CONFIG of the server is not JSON: %w", err)
		}
		cfg["web_search"] = "disabled"
		b, err := json.Marshal(cfg)
		if err != nil {
			return err
		}
		env["CODEX_CONFIG"] = string(b)
	}
	return nil
}
