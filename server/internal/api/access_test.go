package api_test

import (
	"slices"
	"testing"

	"acorn/internal/domain"
)

type access struct {
	Connection *domain.Connection
	Secret     *domain.Secret
	Bots       []domain.Bot
}

func TestAccessOfConnection(t *testing.T) {
	h := newHarness(t, nil)
	a, b := h.createBot("Ann", nil), h.createBot("Bea", nil)
	var c domain.Connection
	h.do("POST", "/api/connections", map[string]any{"name": "Tool", "transport": "http", "url": "http://127.0.0.1:1/mcp", "botIds": nil}, 201, &c)
	set := func(bot string, on bool) access {
		t.Helper()
		var out access
		h.do("PUT", "/api/access", map[string]any{"kind": "connection", "id": c.ID, "botId": bot, "on": on}, 200, &out)
		return out
	}
	has := func(out access, want ...string) {
		t.Helper()
		got := []string{}
		for _, x := range out.Bots {
			if domain.ConnectionAttached(*out.Connection, x) {
				got = append(got, x.ID)
			}
		}
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Fatalf("may use it: %v, want %v", got, want)
		}
	}
	// Off for one bot really takes it away, though it was open to all.
	has(set(a.ID, false), b.ID)
	has(set(a.ID, true), a.ID, b.ID)
	// "All bots" off takes it from every bot, also from one that comes later.
	out := set("", false)
	has(out)
	if out.Connection.BotIDs == nil {
		t.Fatal("must be a list now")
	}
	has(set(b.ID, true), b.ID)
	has(set(b.ID, false))
	// A bot that lists the connection itself.
	h.do("PATCH", "/api/bots/"+a.ID, map[string]any{"connectionIds": []string{c.ID}}, 200, nil)
	has(set(b.ID, true), a.ID, b.ID)
	has(set(a.ID, false), b.ID)
	if out := set("", true); out.Connection.BotIDs != nil {
		t.Fatalf("all bots must be null, got %v", out.Connection.BotIDs)
	}
	h.do("PUT", "/api/access", map[string]any{"kind": "connection", "id": c.ID, "botId": "nope", "on": true}, 404, nil)
	h.do("PUT", "/api/access", map[string]any{"kind": "tool", "id": c.ID, "on": true}, 400, nil)
}

func TestAccessOfSecret(t *testing.T) {
	h := newHarness(t, nil)
	a, b := h.createBot("Ann", map[string]any{"secretIds": []string{}}), h.createBot("Bea", map[string]any{"secretIds": nil})
	var x domain.Secret
	h.do("POST", "/api/secrets", map[string]any{"name": "KEY_A", "label": "Key", "value": "v", "botIds": nil}, 201, &x)
	set := func(bot string, on bool, want ...string) {
		t.Helper()
		var out access
		h.do("PUT", "/api/access", map[string]any{"kind": "secret", "id": x.ID, "botId": bot, "on": on}, 200, &out)
		got := []string{}
		for _, y := range out.Bots {
			if domain.SecretAllowed(*out.Secret, y) {
				got = append(got, y.ID)
			}
		}
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Fatalf("may use it: %v, want %v", got, want)
		}
	}
	set(a.ID, true, a.ID, b.ID)
	set(b.ID, false, a.ID)
	set(b.ID, true, a.ID, b.ID)
	set("", false)
	set(b.ID, true, b.ID)
	set(b.ID, false)
	set("", true, a.ID, b.ID)
}

// A new secret for a bot that chooses its secrets is one it may use.
func TestNewSecretForABotWithAList(t *testing.T) {
	h := newHarness(t, nil)
	a := h.createBot("Ann", map[string]any{"secretIds": []string{}})
	var x domain.Secret
	h.do("POST", "/api/secrets", map[string]any{"name": "KEY_A", "label": "Key", "value": "v", "botIds": []string{a.ID}}, 201, &x)
	if b := h.bots()[a.ID]; !domain.SecretAllowed(x, b) {
		t.Fatalf("Ann may not use it: %v %v", x.BotIDs, b.SecretIDs)
	}
}
