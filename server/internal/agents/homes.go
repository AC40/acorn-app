package agents

import (
	"os"
	"path/filepath"
)

// CredentialPaths are the paths (relative to HOME) where agent CLIs keep
// their sign-ins. Bot homes link them to the agent home so one sign-in
// serves every bot.
var CredentialPaths = []string{
	".claude",
	".claude.json",
	".codex",
	".gemini",
	".config/github-copilot",
	".copilot",
	".cursor",
	".config/cursor",
	".grok",
	".qwen",
	".kimi",
	".config/goose",
	".local/share/opencode",
	".config/opencode",
	".factory",
	".augment",
}

// CopiedPaths are credential paths that live directly in HOME as files and
// are rewritten by the agent with temp file + rename. Bots get their own copy
// (the real HOME is read-only inside the sandbox).
var CopiedPaths = map[string]bool{".claude.json": true}

// SharedPaths are the credential paths bound read-write into every bot's
// sandbox: the sign-in folders, shared so one sign-in (and its token refresh
// locks) serves every bot.
func SharedPaths() []string {
	var out []string
	for _, p := range CredentialPaths {
		if !CopiedPaths[p] {
			out = append(out, p)
		}
	}
	return out
}

// PrivatePaths are places inside the shared sign-in folders where agents keep
// sessions and history. Each bot gets its own copy, so a bot cannot read
// another bot's (or the operator's) transcripts. A trailing "/" marks folders.
var PrivatePaths = []string{
	".claude/projects/", ".claude/file-history/", ".claude/todos/", ".claude/shell-snapshots/",
	".claude/session-env/", ".claude/debug/", ".claude/plans/", ".claude/history.jsonl",
	".codex/sessions/", ".codex/archived_sessions/", ".codex/log/", ".codex/history.jsonl",
	".gemini/tmp/", ".gemini/history/",
}

// LinkCredentials makes botHome/<p> a symlink to agentHome/<p> for each
// credential path that exists in agentHome and not yet in botHome. Existing
// files in botHome are never replaced.
func LinkCredentials(agentHome, botHome string) error {
	if agentHome == "" || botHome == "" {
		return nil
	}
	ah, _ := filepath.Abs(agentHome)
	bh, _ := filepath.Abs(botHome)
	if ah == bh {
		return nil
	}
	if err := os.MkdirAll(bh, 0o755); err != nil {
		return err
	}
	for _, rel := range CredentialPaths {
		src := filepath.Join(ah, rel)
		if _, err := os.Lstat(src); err != nil {
			continue
		}
		dst := filepath.Join(bh, rel)
		if CopiedPaths[rel] {
			if err := copyIfMissing(src, dst); err != nil {
				return err
			}
			continue
		}
		if fi, err := os.Lstat(dst); err == nil {
			// Repair a dangling link that points at our source.
			if fi.Mode()&os.ModeSymlink != 0 {
				if t, _ := os.Readlink(dst); t == src {
					continue
				}
			}
			continue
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

// copyIfMissing gives the bot its own copy of a file (replacing an older
// symlink to the agent home's file).
func copyIfMissing(src, dst string) error {
	if fi, err := os.Lstat(dst); err == nil {
		if fi.Mode()&os.ModeSymlink == 0 {
			return nil
		}
		if err := os.Remove(dst); err != nil {
			return err
		}
	}
	b, err := os.ReadFile(src)
	if err != nil {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	return os.WriteFile(dst, b, 0o600)
}

// SiblingBin returns the path of another program installed next to an
// agent's command (the codex CLI next to codex-acp), or "".
func (s *Service) SiblingBin(id, name string) string {
	in, ok := s.readInstall(id)
	if !ok || in.Command == "" {
		return ""
	}
	return siblingBin(in, name)
}

// AgentEnv is the environment agent processes run with (HOME included).
func (s *Service) AgentEnv(id string) []string {
	in, _ := s.readInstall(id)
	return s.agentEnv(in, s.cfg.AgentHome)
}
