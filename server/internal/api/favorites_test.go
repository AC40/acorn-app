package api_test

import (
	"testing"

	"acorn/internal/domain"
)

func TestFavoriteModels(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	var out struct {
		Favorites []domain.FavoriteModel `json:"favorites"`
	}
	put := func(kind, source, model string, on bool, status int) {
		t.Helper()
		body := map[string]any{"kind": kind, "model": model, "favorite": on}
		if kind == "acp" {
			body["agentId"] = source
		} else {
			body["provider"] = source
		}
		out.Favorites = nil
		if status == 200 {
			h.do("PUT", "/api/favorite-models", body, status, &out)
		} else {
			h.do("PUT", "/api/favorite-models", body, status, nil)
		}
	}
	h.do("GET", "/api/brains", nil, 200, &out)
	if out.Favorites == nil || len(out.Favorites) != 0 {
		t.Fatalf("%+v", out)
	}
	put("acp", "claude-acp", "opus", true, 200)
	put("api", "openrouter", "opus", true, 200)
	put("acp", "claude-acp", "opus", true, 200) // twice is once
	if len(out.Favorites) != 2 {
		t.Fatalf("%+v", out)
	}
	put("acp", "claude-acp", "opus", false, 200)
	h.do("GET", "/api/brains", nil, 200, &out)
	if len(out.Favorites) != 1 || out.Favorites[0] != (domain.FavoriteModel{Kind: "api", Provider: "openrouter", Model: "opus"}) {
		t.Fatalf("%+v", out)
	}
	put("acp", "", "opus", true, 400)
	put("acp", "claude-acp", "", true, 400)
}

func TestAgentSettings(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	var s domain.AgentSettings
	h.do("GET", "/api/agent-settings", nil, 200, &s)
	if s.AutoUpdate {
		t.Fatal("on by default")
	}
	h.do("PUT", "/api/agent-settings", map[string]any{"autoUpdate": true}, 200, nil)
	h.do("GET", "/api/agent-settings", nil, 200, &s)
	if !s.AutoUpdate {
		t.Fatal("not kept")
	}
}
