package agents

import (
	"encoding/json"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"

	"acorn/internal/domain"
	"acorn/internal/sandbox"
)

// AgentDirs are the folders (relative to HOME) where agent programs keep their
// sign-ins, and what a bot in the sandbox gets of each. It has its own folder
// and sees nothing of the real one that is not listed here (sandbox/agentdirs.go
// says why). Without a sandbox, a bot's home links to the folders themselves.
//
// Files with sign-ins to MCP servers (.credentials.json of Codex, mcp-auth.json
// of OpenCode) are left out: they are the user's own connections, and a bot has
// those that the user gave it in Acorn.
//
// Seen in the source of the program or by trying it: .claude, .codex, .gemini,
// .qwen, .kimi, goose. The others follow their documentation.
func AgentDirs() []sandbox.AgentDir {
	claude := sandbox.AgentDir{Dir: ".claude", SignIn: []string{".credentials.json"},
		Env: "CLAUDE_SECURESTORAGE_CONFIG_DIR", Lock: ".oauth_refresh.lock"}
	if runtime.GOOS == "darwin" {
		claude = sandbox.AgentDir{Dir: ".claude"} // in the keychain (sandbox/keychain.go)
	}
	return []sandbox.AgentDir{
		claude,
		{Dir: ".codex", SignIn: []string{"auth.json"}, Copy: []string{"config.toml", "installation_id"},
			Read: []string{"AGENTS.md", "AGENTS.override.md", "rules", "prompts", "skills", "plugins"}},
		// Antigravity keeps its sign-in in there too.
		{Dir: ".gemini", SignIn: []string{"oauth_creds.json", "google_accounts.json", "antigravity-cli/antigravity-oauth-token"},
			Copy: []string{"settings.json", "installation_id", "antigravity-cli/settings.json", "antigravity-cli/installation_id"},
			Read: []string{"GEMINI.md", "commands", "extensions", "skills"}},
		{Dir: ".config/github-copilot", Copy: []string{"apps.json", "hosts.json"}},
		// The sign-in of Copilot is in config.json and is not renewed.
		{Dir: ".copilot", Copy: []string{"config.json", "settings.json", "mcp-config.json"},
			Read: []string{"copilot-instructions.md", "agents", "skills"}},
		{Dir: ".cursor", Copy: []string{"cli-config.json", "mcp.json"}, Read: []string{"rules", "commands", "skills", "agents"}},
		{Dir: ".config/cursor", SignIn: []string{"auth.json"}, Copy: []string{"cli-config.json"}},
		{Dir: ".grok", SignIn: []string{"auth.json"}, Copy: []string{"config.toml", "user-settings.json"},
			Read: []string{"AGENTS.md", "commands", "skills"}},
		{Dir: ".qwen", SignIn: []string{"oauth_creds.json"}, Copy: []string{"settings.json", ".env", "installation_id"},
			Read: []string{"QWEN.md", "commands", "extensions", "skills", "agents"}},
		{Dir: ".kimi", SignIn: []string{"credentials/"}, Copy: []string{"config.toml", "config.json", "mcp.json", "device_id"}, Read: []string{"skills"}},
		{Dir: ".config/goose", Copy: []string{"config.yaml", "secrets.yaml"}, Read: []string{".goosehints"}},
		{Dir: ".local/share/opencode", SignIn: []string{"auth.json"}},
		{Dir: ".config/opencode", Copy: []string{"opencode.json", "opencode.jsonc", "config.json"},
			Read: []string{"AGENTS.md", "agent", "agents", "command", "commands", "mode", "modes", "plugin", "plugins", "skill", "skills", "tool", "tools"}},
		{Dir: ".factory", SignIn: []string{"auth.json", "auth.encrypted", "auth.v2.file"}, Copy: []string{"auth.v2.key", "settings.json", "config.json", "mcp.json"},
			Read: []string{"AGENTS.md", "commands", "droids", "skills"}},
		{Dir: ".augment", SignIn: []string{"session.json"}, Copy: []string{"settings.json"}, Read: []string{"commands", "rules", "skills", "agents"}},
	}
}

// prepareHome puts into a bot's home what its agents need of the agent home.
// The sandbox makes the links to the agent folders itself.
func (s *Service) prepareHome(botHome string) error {
	agentHome, err := filepath.Abs(s.cfg.AgentHome)
	if err != nil {
		return err
	}
	if botHome, err = filepath.Abs(botHome); err != nil || botHome == agentHome {
		return err
	}
	if err := os.MkdirAll(botHome, 0o755); err != nil {
		return err
	}
	if err := copyClaudeState(agentHome, botHome); err != nil {
		return err
	}
	if s.cfg.Boxed {
		return nil
	}
	return linkFolders(agentHome, botHome)
}

// linkFolders makes <bot home>/<folder> a link to the agent home for each agent
// folder that is there. What the bot has itself is never replaced, only a link
// that the sandbox made.
func linkFolders(agentHome, botHome string) error {
	for _, d := range AgentDirs() {
		src, dst := filepath.Join(agentHome, d.Dir), filepath.Join(botHome, d.Dir)
		if _, err := os.Stat(src); err != nil {
			continue
		}
		if to, err := os.Readlink(dst); err == nil && to == sandbox.HomeLink(d.Dir) {
			if err := os.Remove(dst); err != nil {
				return err
			}
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		if err := os.Symlink(src, dst); err != nil && !os.IsExist(err) {
			return err
		}
	}
	return nil
}

// claudeStateFile is where Claude Code notes what it knows about its user.
const claudeStateFile = ".claude.json"

// claudeState are the entries of it that a bot gets: enough to be signed in and
// to start without the questions of a first start. The rest is the user's: the
// MCP servers with their keys, and the list of projects.
var claudeState = []string{"hasCompletedOnboarding", "lastOnboardingVersion", "oauthAccount",
	"primaryApiKey", "customApiKeyResponses"} // the sign-in with an account of the Claude Console

// copyClaudeState gives the bot a file of its own: Claude Code replaces it all
// the time. A copy that still has what is the user's is cut down.
func copyClaudeState(agentHome, botHome string) error {
	root, err := os.OpenRoot(botHome)
	if err != nil {
		return err
	}
	defer root.Close()
	b, fi, err := sandbox.ReadPlain(root, claudeStateFile)
	if err == nil {
		have, ok := jsonObject(b)
		if ok && !hasUsersState(have, filepath.Dir(botHome)) {
			return nil
		}
		if ok {
			// First these: a file that is cut down is not looked at again.
			if err := dropOldClaudeState(filepath.Dir(botHome)); err != nil {
				return err
			}
			return sandbox.ReplaceFile(root, claudeStateFile, pickState(have), fi)
		}
	}
	// There is none, or none that Claude Code can read.
	src := filepath.Join(agentHome, claudeStateFile)
	if fi, err = os.Stat(src); err != nil {
		return nil // the user does not have Claude Code
	}
	if b, err = os.ReadFile(src); err != nil {
		return err
	}
	users, ok := jsonObject(b)
	if !ok {
		slog.Warn("agents: a bot starts without the state of Claude Code, because the file is not readable", "file", src)
		return nil
	}
	return sandbox.ReplaceFile(root, claudeStateFile, pickState(users), fi)
}

// dropOldClaudeState removes the older versions of the file (.backup.<time>, or
// .tmp.<…> of a program that was ended) that Claude Code leaves in the home and
// in its own folder. No link is followed out of the bot's
// folder: without a sandbox, ~/.claude is the user's.
func dropOldClaudeState(botDir string) error {
	root, err := os.OpenRoot(botDir)
	if err != nil {
		return err
	}
	defer root.Close()
	for _, dir := range []string{"home", filepath.Join(sandbox.OwnAgents, ".claude", "backups")} {
		old, err := fs.Glob(root.FS(), filepath.Join(dir, claudeStateFile+".*"))
		if err != nil {
			return err
		}
		for _, f := range old {
			if err := root.RemoveAll(f); err != nil {
				return err
			}
		}
	}
	return nil
}

func jsonObject(b []byte) (map[string]json.RawMessage, bool) {
	var m map[string]json.RawMessage
	err := json.Unmarshal(b, &m)
	return m, err == nil && m != nil
}

// hasUsersState reports whether a bot's file is more than Claude Code writes
// for the bot itself.
func hasUsersState(state map[string]json.RawMessage, botDir string) bool {
	if servers, _ := jsonObject(state["mcpServers"]); len(servers) > 0 {
		return true
	}
	projects, _ := jsonObject(state["projects"])
	for dir := range projects {
		if rel, err := filepath.Rel(botDir, dir); err != nil || !filepath.IsLocal(rel) {
			return true
		}
	}
	return false
}

func pickState(state map[string]json.RawMessage) []byte {
	out := map[string]json.RawMessage{}
	for _, k := range claudeState {
		if v, ok := state[k]; ok {
			out[k] = v
		}
	}
	return domain.MustJSON(out)
}

// SiblingBin returns the path of another program installed next to an
// agent's command (the codex CLI next to codex-acp), or "".
func (s *Service) SiblingBin(id, name string) string {
	in, ok := s.readInstall(id)
	if !ok {
		return ""
	}
	return siblingBin(in, name)
}

// AgentEnv is the environment agent processes run with (HOME included).
func (s *Service) AgentEnv(id string) []string {
	in, _ := s.readInstall(id)
	return s.agentEnv(in, s.cfg.AgentHome)
}
