package agents

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// profile holds what Acorn knows about a specific agent beyond the registry.
type profile struct {
	// DefaultMode is set on new sessions (see acp.Options.DefaultMode).
	DefaultMode string
	// HookList and SafeMode: see acp.Options.
	HookList, SafeMode string
	// MetaSystemPrompt: see acp.Options.MetaSystemPrompt.
	MetaSystemPrompt bool
	// SessionMeta: see acp.Options.SessionMeta.
	SessionMeta map[string]any
	// BareMeta: see acp.Options.BareMeta.
	BareMeta map[string]any
	// Env is set for the agent process of a bot.
	Env map[string]string
	// CredFiles (relative to HOME) mean "signed in" when present.
	CredFiles []string
	// EnvKeys mean "signed in" when set in the agent environment.
	EnvKeys []string
	// AuthMethod returns the ACP authenticate method to call before
	// session/new ("" for none).
	AuthMethod func(home string, env map[string]string) string
	// Login builds the sign-in command when the agent offers no ACP
	// terminal method (or the caller picked a non-terminal method).
	Login func(in *Install, home string) *LoginSpec
	// Logout signs out ("" methods use ACP logout).
	Logout func(in *Install, home string) *LoginSpec
	// PreferArgs ranks ACP terminal methods: the first whose args contain
	// one of these wins.
	PreferArgs []string
}

func siblingBin(in *Install, name string) string {
	p := filepath.Join(filepath.Dir(in.Command), name)
	if _, err := os.Stat(p); err == nil {
		return p
	}
	return ""
}

// claudeAIConnections is "true" only when the server was started with
// ENABLE_CLAUDEAI_MCP_SERVERS=true.
func claudeAIConnections() string {
	if on, _ := strconv.ParseBool(os.Getenv("ENABLE_CLAUDEAI_MCP_SERVERS")); on {
		return "true"
	}
	return "false"
}

// claudeTools are the tools of Claude Code itself that a bot gets; those of
// Acorn and its connections come on top. It is a list of what is allowed,
// because Claude Code gets new tools all the time, and many act on the
// operator's own account behind the shared sign-in: they publish pages, start
// cloud jobs, notify the operator's phone or write to their other sessions,
// past Acorn's approvals. Those that wait or wake up later (Monitor,
// ScheduleWakeup, Workflow) are left out too: they cannot wake a bot. A name
// that a version does not know is ignored.
var claudeTools = []string{"Bash", "Read", "Edit", "Write", "NotebookEdit", "WebSearch", "WebFetch", "Skill", "ToolSearch",
	"Task", "Agent", "TaskStop", "TaskOutput",
	"AskUserQuestion", "EnterPlanMode", "ExitPlanMode", "EnterWorktree", "ExitWorktree",
	"McpTaskCheck", "ListMcpResourcesTool", "ReadMcpResourceTool", "ReadMcpResourceDirTool"}

// claudeAccountTools are connections that Claude Code brings along itself.
// The list of tools above does not speak about connections.
var claudeAccountTools = []string{"mcp__claude-artifacts", "mcp__claude-code-remote"}

// codexConfig adds features.apps=false to the operator's own CODEX_CONFIG
// (JSON), unless that says something about apps itself.
func codexConfig(own string) string {
	cfg := map[string]any{}
	if own != "" && json.Unmarshal([]byte(own), &cfg) != nil {
		return own // broken: Codex tells the operator
	}
	if cfg == nil { // "null"
		cfg = map[string]any{}
	}
	if _, set := cfg["features.apps"]; !set {
		features, ok := cfg["features"].(map[string]any)
		if !ok {
			features = map[string]any{}
		}
		if _, set := features["apps"]; !set {
			features["apps"] = false
		}
		cfg["features"] = features
	}
	b, err := json.Marshal(cfg)
	if err != nil {
		return own
	}
	return string(b)
}

var profiles = map[string]profile{
	"claude-acp": {
		DefaultMode:      "default",
		MetaSystemPrompt: true,
		// Bot homes link ~/.claude so all bots share one sign-in (and its
		// refresh locks). Loading no setting sources keeps the operator's
		// own CLAUDE.md, hooks, plugins and permissions out of every bot;
		// Acorn sends the bot's instructions as the system prompt.
		SessionMeta: map[string]any{"claudeCode": map[string]any{"options": map[string]any{"settingSources": []string{},
			"tools": claudeTools, "disallowedTools": claudeAccountTools}}},
		BareMeta: map[string]any{"claudeCode": map[string]any{"options": map[string]any{"settingSources": []string{}, "tools": []string{}}}},
		// Its own background shells, subagents and timers live only as long as
		// the session and cannot wake the bot, so "I will tell you when it is
		// done" would be an empty promise. Acorn has task_start and routines.
		Env: map[string]string{"CLAUDE_CODE_DISABLE_BACKGROUND_TASKS": "1", "CLAUDE_CODE_DISABLE_CRON": "1",
			// Bots share the operator's sign-in, and with it would come all
			// connections of their claude.ai account (mail, files, notes),
			// past the connections and switches of Acorn.
			"ENABLE_CLAUDEAI_MCP_SERVERS": claudeAIConnections()},
		CredFiles:  []string{".claude/.credentials.json"},
		EnvKeys:    []string{"ANTHROPIC_API_KEY", "CLAUDE_CODE_OAUTH_TOKEN"},
		PreferArgs: []string{"--claudeai"},
		Logout: func(in *Install, home string) *LoginSpec {
			return &LoginSpec{Command: in.Command, Args: append(append([]string(nil), in.Args...), "--cli", "auth", "logout")}
		},
	},
	"codex-acp": {
		// Its tool calls come to Acorn through a hook (codexhook.go).
		DefaultMode: "agent-full-access",
		HookList:    codexHookList,
		SafeMode:    "read-only",
		// The same for the apps connected to the operator's ChatGPT account.
		Env:       map[string]string{"CODEX_CONFIG": codexConfig(os.Getenv("CODEX_CONFIG"))},
		CredFiles: []string{".codex/auth.json"},
		EnvKeys:   []string{"OPENAI_API_KEY", "CODEX_API_KEY"},
		Login: func(in *Install, home string) *LoginSpec {
			bin := siblingBin(in, "codex")
			if bin == "" {
				return nil
			}
			return &LoginSpec{Command: bin, Args: []string{"login", "--device-auth"}}
		},
		Logout: func(in *Install, home string) *LoginSpec {
			bin := siblingBin(in, "codex")
			if bin == "" {
				return nil
			}
			return &LoginSpec{Command: bin, Args: []string{"logout"}}
		},
	},
	"gemini": {
		CredFiles: []string{".gemini/oauth_creds.json"},
		EnvKeys:   []string{"GEMINI_API_KEY", "GOOGLE_API_KEY"},
		AuthMethod: func(home string, env map[string]string) string {
			if _, err := os.Stat(filepath.Join(home, ".gemini", "oauth_creds.json")); err == nil {
				return "oauth-personal"
			}
			if env["GEMINI_API_KEY"] != "" || os.Getenv("GEMINI_API_KEY") != "" {
				return "gemini-api-key"
			}
			return ""
		},
		Login: func(in *Install, home string) *LoginSpec {
			_ = ensureGeminiAuthType(home)
			// The interactive CLI (without --acp) prints the URL and asks
			// for the code when NO_BROWSER is set.
			return &LoginSpec{Command: in.Command, Env: []string{"NO_BROWSER=true"}}
		},
	},
	"github-copilot-cli": {
		CredFiles: []string{".copilot/config.json", ".config/github-copilot/apps.json", ".config/github-copilot/hosts.json"},
		EnvKeys:   []string{"COPILOT_GITHUB_TOKEN", "GH_TOKEN", "GITHUB_TOKEN"},
		Login: func(in *Install, home string) *LoginSpec {
			return &LoginSpec{Command: in.Command, Args: []string{"login"}}
		},
		Logout: func(in *Install, home string) *LoginSpec {
			return &LoginSpec{Command: in.Command, Args: []string{"logout"}}
		},
	},
	"cursor": {
		EnvKeys: []string{"CURSOR_API_KEY"},
		Login: func(in *Install, home string) *LoginSpec {
			return &LoginSpec{Command: in.Command, Args: []string{"login"}, Env: []string{"NO_OPEN_BROWSER=1"}}
		},
		Logout: func(in *Install, home string) *LoginSpec {
			return &LoginSpec{Command: in.Command, Args: []string{"logout"}}
		},
	},
}

// ensureGeminiAuthType selects Google sign-in in ~/.gemini/settings.json
// when no auth type is chosen yet, so the CLI goes straight to the URL.
func ensureGeminiAuthType(home string) error {
	p := filepath.Join(home, ".gemini", "settings.json")
	settings := map[string]any{}
	if b, err := os.ReadFile(p); err == nil {
		if json.Unmarshal(b, &settings) != nil {
			return nil // do not touch a file we cannot parse
		}
	}
	sec, _ := settings["security"].(map[string]any)
	if sec == nil {
		sec = map[string]any{}
	}
	auth, _ := sec["auth"].(map[string]any)
	if auth == nil {
		auth = map[string]any{}
	}
	if s, _ := auth["selectedType"].(string); s != "" {
		return nil
	}
	auth["selectedType"] = "oauth-personal"
	sec["auth"] = auth
	settings["security"] = sec
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(settings, "", "  ")
	return os.WriteFile(p, b, 0o600)
}

// credCheck returns a function that reports whether any credential file of
// the profile exists in home.
func (p profile) credCheck(home string) func() bool {
	if len(p.CredFiles) == 0 {
		return nil
	}
	return func() bool {
		for _, f := range p.CredFiles {
			if st, err := os.Stat(filepath.Join(home, f)); err == nil && st.Size() > 0 {
				return true
			}
		}
		return false
	}
}

// credChanged returns a function that reports whether a credential file
// was created or changed after the call. A sign-in flow uses it, so a file
// that is already there (an old or expired sign-in) does not end the flow
// as "signed in" before the user has done anything.
func (p profile) credChanged(home string) func() bool {
	if len(p.CredFiles) == 0 {
		return nil
	}
	type stamp struct {
		mod  time.Time
		size int64
	}
	before := map[string]stamp{}
	for _, f := range p.CredFiles {
		if st, err := os.Stat(filepath.Join(home, f)); err == nil {
			before[f] = stamp{st.ModTime(), st.Size()}
		}
	}
	return func() bool {
		for _, f := range p.CredFiles {
			st, err := os.Stat(filepath.Join(home, f))
			if err != nil || st.Size() == 0 {
				continue
			}
			if b, ok := before[f]; !ok || !st.ModTime().Equal(b.mod) || st.Size() != b.size {
				return true
			}
		}
		return false
	}
}

func envHasAny(keys []string, extra map[string]string) bool {
	for _, k := range keys {
		if strings.TrimSpace(extra[k]) != "" || strings.TrimSpace(os.Getenv(k)) != "" {
			return true
		}
	}
	return false
}
