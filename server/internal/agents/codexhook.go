package agents

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"strings"
	"time"

	"acorn/internal/acp"
)

// Codex decides by itself which of its tools run: in its own sandbox without
// a word, and past it after a review by another model. Acorn's rules, presets
// and safety check would never hear of a command. So Acorn gives it a hook
// that runs "acorn hook codex" before each tool and stops the tool on a no
// (engine.CheckTool). With the hook in place Codex needs no sandbox of its
// own; the bot's sandbox is around it. (Codex's own one cannot start in a
// bot's folder anyway: ~/.codex is a link there.)
//
// Codex runs a hook only when its hash is trusted. The hash is passed along
// with the hook, so nothing is written to the ~/.codex of the user.

const (
	codexHookList = "_codex/hooks/list"
	// A person may answer days later. Without a limit of its own Codex would
	// take 10 minutes, and a hook that ran out of time does not stop a tool.
	codexHookSeconds = 30 * 24 * 3600
)

// codexHookCommand is what Codex runs. When the program is missing or
// crashes, the tool does not run either.
func codexHookCommand(acorn string) string {
	return "'" + strings.ReplaceAll(acorn, "'", `'\''`) + "' hook codex || exit 2"
}

// withCodexHook adds the hook to a CODEX_CONFIG, before hooks of the
// operator. state says which hooks are trusted (nil = none).
func withCodexHook(config, command string, state map[string]any) string {
	cfg := map[string]any{}
	if json.Unmarshal([]byte(config), &cfg) != nil || cfg == nil {
		return config
	}
	hooks, _ := cfg["hooks"].(map[string]any)
	if hooks == nil {
		hooks = map[string]any{}
	}
	own, _ := hooks["PreToolUse"].([]any)
	hooks["PreToolUse"] = append([]any{map[string]any{"matcher": "", "hooks": []any{
		map[string]any{"type": "command", "command": command, "timeout": codexHookSeconds}}}}, own...)
	if state != nil {
		all, _ := hooks["state"].(map[string]any)
		if all == nil {
			all = map[string]any{}
		}
		for k, v := range state {
			all[k] = v
		}
		hooks["state"] = all
	}
	cfg["hooks"] = hooks
	b, err := json.Marshal(cfg)
	if err != nil {
		return config
	}
	return string(b)
}

// codexHookState asks the installed Codex for the hash of the hook, in an
// empty Codex home. The answer is kept until another version is installed.
func (s *Service) codexHookState(in *Install, config, command string) map[string]any {
	key := in.Version + "\n" + in.Command + "\n" + config + "\n" + command
	s.hookMu.Lock()
	defer s.hookMu.Unlock()
	if s.hookKey == key {
		return s.hookState
	}
	state, err := s.readCodexHook(in, config, command)
	if err != nil {
		slog.Warn("agents: connect the approvals to Codex", "err", err)
		return nil // tried again for the next session
	}
	s.hookKey, s.hookState = key, state
	return state
}

func (s *Service) readCodexHook(in *Install, config, command string) (map[string]any, error) {
	dir, err := os.MkdirTemp("", "acorn-codex-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	env := map[string]string{"CODEX_HOME": dir, "CODEX_CONFIG": withCodexHook(config, command, nil)}
	a, err := acp.Start(ctx, acp.Command{Path: in.Command, Args: in.Args, Dir: dir, Env: s.agentEnv(in, dir, env)}, acp.StartOptions{ClientVer: s.cfg.ClientVersion})
	if err != nil {
		return nil, err
	}
	defer a.Close()
	h, err := acp.FindHook(ctx, a, codexHookList, dir, command)
	if err != nil {
		return nil, err
	}
	return map[string]any{h.Key: map[string]any{"trusted_hash": h.Hash}}, nil
}
