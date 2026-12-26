package api_test

import (
	"testing"

	"acorn/internal/engine/fakeruntime"
)

// A brain a bot runs on cannot be removed; the error names the bot.
func TestRemoveBrainInUse(t *testing.T) {
	t.Parallel()
	h := newHarness(t, fakeruntime.Echo)
	h.createBot("Ada", nil)
	var e apiErr
	h.do("DELETE", "/api/agents/fake", nil, 409, &e)
	if e.Error.Code != "agent_in_use" || e.Error.Message != "A bot still runs on this agent: Ada." {
		t.Fatalf("%+v", e)
	}
	h.createBot("Bob", map[string]any{"brain": map[string]any{"kind": "api", "provider": "anthropic", "model": "m"}})
	h.do("DELETE", "/api/providers/anthropic", nil, 409, &e)
	if e.Error.Code != "provider_in_use" {
		t.Fatalf("%+v", e)
	}
	// A provider no bot uses passes the check (this test server has none saved).
	h.do("DELETE", "/api/providers/openai", nil, 404, nil)
}
