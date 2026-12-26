package agents

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"acorn/internal/acp"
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
	// Env is set for the agent process of a bot (nil for none).
	Env func(Config) map[string]string
	// CredFiles (relative to HOME) mean "signed in" when present.
	CredFiles []string
	// EnvKeys mean "signed in" when set in the agent environment.
	EnvKeys []string
	// AuthMethod returns the ACP authenticate method to call before
	// session/new ("" for none).
	AuthMethod func(home string, env map[string]string) string
	// Login builds the sign-in command when the agent offers no ACP
	// terminal method (or the caller picked a non-terminal method). It
	// returns nil when this install has no such command.
	Login func(in *install, home string) (*loginSpec, error)
	// LogoutFiles (relative to HOME) are removed to sign out.
	LogoutFiles []string
	// Logout builds the command that signs out. Without one, and without
	// LogoutFiles, the agent is asked over ACP.
	Logout func(in *install) *loginSpec
	// PreferArg: among the ACP terminal methods, the one with this argument
	// wins, else the first.
	PreferArg string
}

func siblingBin(in *install, name string) string {
	p := filepath.Join(filepath.Dir(in.Command), name)
	if _, err := os.Stat(p); err == nil {
		return p
	}
	return ""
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
		// Loading no setting sources keeps the operator's own CLAUDE.md, hooks,
		// plugins and permissions out of every bot; Acorn sends the bot's
		// instructions as the system prompt.
		SessionMeta: map[string]any{"claudeCode": map[string]any{"options": map[string]any{"settingSources": []string{},
			"tools": claudeTools, "disallowedTools": claudeAccountTools}}},
		BareMeta: map[string]any{"claudeCode": map[string]any{"options": map[string]any{"settingSources": []string{}, "tools": []string{}}}},
		// Its own background shells, subagents and timers live only as long as
		// the session and cannot wake the bot, so "I will tell you when it is
		// done" would be an empty promise. Acorn has task_start and routines.
		Env: func(c Config) map[string]string {
			return map[string]string{"CLAUDE_CODE_DISABLE_BACKGROUND_TASKS": "1", "CLAUDE_CODE_DISABLE_CRON": "1",
				// Bots share the operator's sign-in, and with it would come all
				// connections of their claude.ai account (mail, files, notes),
				// past the connections and switches of Acorn.
				"ENABLE_CLAUDEAI_MCP_SERVERS": strconv.FormatBool(c.ClaudeAIConnections)}
		},
		CredFiles: []string{".claude/.credentials.json"},
		EnvKeys:   []string{"ANTHROPIC_API_KEY", "CLAUDE_CODE_OAUTH_TOKEN"},
		PreferArg: "--claudeai",
		Logout: func(in *install) *loginSpec {
			return &loginSpec{Command: in.Command, Args: append(append([]string(nil), in.Args...), "--cli", "auth", "logout")}
		},
	},
	"codex-acp": {
		// Its tool calls come to Acorn through a hook (codexhook.go).
		DefaultMode: "agent-full-access",
		HookList:    codexHookList,
		SafeMode:    "read-only",
		// The same for the apps connected to the operator's ChatGPT account.
		Env:       func(c Config) map[string]string { return map[string]string{"CODEX_CONFIG": codexConfig(c.CodexConfig)} },
		CredFiles: []string{".codex/auth.json"},
		EnvKeys:   []string{"OPENAI_API_KEY", "CODEX_API_KEY"},
		Login: func(in *install, home string) (*loginSpec, error) {
			bin := siblingBin(in, "codex")
			if bin == "" {
				return nil, nil
			}
			return &loginSpec{Command: bin, Args: []string{"login", "--device-auth"}}, nil
		},
		Logout: func(in *install) *loginSpec {
			bin := siblingBin(in, "codex")
			if bin == "" {
				return nil
			}
			return &loginSpec{Command: bin, Args: []string{"logout"}}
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
		Login: func(in *install, home string) (*loginSpec, error) {
			if err := ensureGeminiAuthType(home); err != nil {
				return nil, err
			}
			// The interactive CLI (without --acp) prints the URL and asks
			// for the code when NO_BROWSER is set.
			return &loginSpec{Command: in.Command, Env: []string{"NO_BROWSER=true"}}, nil
		},
		LogoutFiles: []string{".gemini/oauth_creds.json", ".gemini/google_accounts.json"},
	},
	"github-copilot-cli": {
		CredFiles: []string{".copilot/config.json", ".config/github-copilot/apps.json", ".config/github-copilot/hosts.json"},
		EnvKeys:   []string{"COPILOT_GITHUB_TOKEN", "GH_TOKEN", "GITHUB_TOKEN"},
		Login: func(in *install, home string) (*loginSpec, error) {
			return &loginSpec{Command: in.Command, Args: []string{"login"}}, nil
		},
		Logout: func(in *install) *loginSpec {
			return &loginSpec{Command: in.Command, Args: []string{"logout"}}
		},
	},
	"cursor": {
		EnvKeys: []string{"CURSOR_API_KEY"},
		Login: func(in *install, home string) (*loginSpec, error) {
			return &loginSpec{Command: in.Command, Args: []string{"login"}, Env: []string{"NO_OPEN_BROWSER=1"}}, nil
		},
		Logout: func(in *install) *loginSpec {
			return &loginSpec{Command: in.Command, Args: []string{"logout"}}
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

// hasCredentials reports whether a credential file of the profile is in home.
func (p profile) hasCredentials(home string) bool {
	return slices.ContainsFunc(p.CredFiles, func(f string) bool {
		st, err := os.Stat(filepath.Join(home, f))
		return err == nil && st.Size() > 0
	})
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

// bestTerminal picks the ACP terminal method to sign in with (nil for none).
func (p profile) bestTerminal(methods []acp.AuthMethod) *acp.AuthMethod {
	var first *acp.AuthMethod
	for i := range methods {
		m := &methods[i]
		if !m.IsTerminal() {
			continue
		}
		_, args, _ := m.TerminalCommand()
		if p.PreferArg != "" && slices.Contains(args, p.PreferArg) {
			return m
		}
		if first == nil {
			first = m
		}
	}
	return first
}
