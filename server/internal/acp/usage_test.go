package acp

import (
	"testing"

	"acorn/internal/runtime"
)

func TestTurnUsageCostAndCache(t *testing.T) {
	r := New(runtime.Brain{Kind: "acp", AgentID: "claude-acp"}, Options{AgentID: "claude-acp"})
	t1 := &turnState{usage: &runtime.Usage{ContextTokens: 5000, ContextWindow: 200000}, cost: 0.40, haveCost: true, model: "claude-opus-5-5"}
	u := r.turnUsage(t1, &PromptUsage{InputTokens: 10, OutputTokens: 20, CachedReadTokens: 1000, CachedWriteTokens: 200})
	if u.InputTokensWithCache != 1210 || u.CacheReadTokens != 1000 || u.CacheWriteTokens != 200 || u.OutputTokens != 20 ||
		u.CostUSD != 0.40 || u.CostSource != "agent" || u.Model != "claude-opus-5-5" || u.ContextWindow != 200000 {
		t.Fatalf("turn 1 = %+v", u)
	}
	u = r.turnUsage(&turnState{cost: 0.65, haveCost: true}, &PromptUsage{InputTokens: 1, OutputTokens: 1})
	if d := u.CostUSD - 0.25; d > 1e-9 || d < -1e-9 {
		t.Fatalf("turn 2 cost = %v", u.CostUSD)
	}
	u = r.turnUsage(&turnState{cost: 0.1, haveCost: true}, nil)
	if u.CostUSD != 0.1 {
		t.Fatalf("restart cost = %v", u.CostUSD)
	}
	if r.turnUsage(&turnState{}, nil) != nil {
		t.Fatal("usage without data")
	}

	r.costBase = 2
	if u = r.turnUsage(&turnState{cost: 2.5, haveCost: true}, nil); u.CostUSD != 0.5 || u.SessionCostUSD != 2.5 {
		t.Fatalf("resumed cost = %+v", u)
	}

	c := New(runtime.Brain{Kind: "acp", AgentID: "codex-acp"}, Options{AgentID: "codex-acp"})
	u = c.turnUsage(&turnState{}, &PromptUsage{InputTokens: 1000, OutputTokens: 5, CachedReadTokens: 800})
	if u.InputTokensWithCache != 1000 || u.CacheReadTokens != 800 || u.CostKnown {
		t.Fatalf("codex = %+v", u)
	}
}
