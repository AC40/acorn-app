package api_test

import (
	"slices"
	"testing"

	"acorn/internal/domain"
)

func TestConnectionRecords(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	live := h.app.API.Connections.(*fakeConnections)
	for _, bad := range []map[string]any{
		{"transport": "http", "url": "https://x.example/mcp"},
		{"name": "T", "transport": "http", "url": "ftp://x.example"},
		{"name": "T", "transport": "stdio", "command": " "},
		{"name": "T", "transport": "pigeon"},
		{"name": "T", "transport": "stdio", "command": "t", "env": []map[string]any{{"name": "A", "value": "1", "secretRef": "A"}}},
	} {
		h.do("POST", "/api/connections", bad, 400, nil)
	}
	var c domain.Connection
	h.do("POST", "/api/connections", map[string]any{"name": "Tool", "transport": "http", "url": "https://x.example/mcp",
		"headers": []map[string]any{{"name": "authorization", "secretRef": "KEY"}}}, 201, &c)
	if c.Status != "unknown" || c.Auth != "header" || len(live.calls) != 0 {
		t.Fatalf("%+v, calls %v", c, live.calls)
	}

	// What a change leaves out stays, and the running connection starts again.
	id := c.ID
	c = domain.Connection{}
	h.do("PATCH", "/api/connections/"+id, map[string]any{"name": "Better"}, 200, &c)
	if c.Name != "Better" || domain.Deref(c.URL) != "https://x.example/mcp" || len(c.Headers) != 1 || c.Auth != "header" {
		t.Fatalf("%+v", c)
	}
	h.do("PATCH", "/api/connections/"+id, map[string]any{"transport": "pigeon"}, 400, nil)
	h.do("DELETE", "/api/connections/"+id, nil, 204, nil)
	h.do("DELETE", "/api/connections/"+id, nil, 404, nil)
	h.do("PATCH", "/api/connections/"+id, map[string]any{"name": "X"}, 404, nil)
	if want := []string{"invalidate " + id, "removing " + id, "invalidate " + id}; !slices.Equal(live.calls, want) {
		t.Fatalf("calls %v", live.calls)
	}
}
