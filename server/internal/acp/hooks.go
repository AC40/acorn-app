package acp

import (
	"context"
	"errors"
)

// Hook is a command an agent runs before each tool.
type Hook struct {
	Key     string `json:"key"`
	Command string `json:"command"`
	Hash    string `json:"currentHash"`
	Event   string `json:"eventName"`
	Enabled bool   `json:"enabled"`
	Trust   string `json:"trustStatus"`
}

// FindHook looks for a command among the hooks of an agent (Codex lists them
// with method).
func FindHook(ctx context.Context, a *Agent, method, cwd, command string) (Hook, error) {
	var resp struct {
		Hooks []Hook `json:"hooks"`
	}
	if err := a.Call(ctx, method, map[string]string{"cwd": cwd}, &resp); err != nil {
		return Hook{}, err
	}
	for _, h := range resp.Hooks {
		if h.Command == command && h.Event == "preToolUse" && h.Enabled && h.Hash != "" {
			return h, nil
		}
	}
	return Hook{}, errors.New("the agent does not know the hook")
}
