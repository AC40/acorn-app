package api_test

import (
	"strings"
	"testing"

	"acorn/internal/auth"
	"acorn/internal/botlimits"
)

func TestBotLimits(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", "") // the watch, not the systemd of the developer
	h := newHarness(t, nil)
	var st botlimits.State
	h.do("GET", "/api/bot-limits", nil, 200, &st)
	if st.Kind != "watch" || !st.All.Empty() || *st.Defaults.Memory < 4<<30 || *st.Defaults.DiskStop || st.Usage == nil || strings.Join(st.Can, " ") != "memory processes disk" {
		t.Fatalf("%+v", st)
	}
	for _, bad := range []map[string]any{{"memory": 1000}, {"processes": 3}, {"cpu": 101}, {"disk": 1}, {"memory": -5}} {
		h.do("PUT", "/api/bot-limits", bad, 400, nil)
	}
	h.do("PUT", "/api/bot-limits", map[string]any{"memory": 2 << 30, "processes": 0}, 200, &st)
	if *st.All.Memory != 2<<30 || *st.All.Processes != 0 || st.All.CPU != nil {
		t.Fatalf("%+v", st.All)
	}

	b := h.createBot("Ada", nil)
	if b.Limits != nil {
		t.Fatalf("%+v", b.Limits)
	}
	path := "/api/bots/" + b.ID
	h.do("PATCH", path, map[string]any{"limits": map[string]any{"memory": 5}}, 400, nil)
	h.do("PATCH", path, map[string]any{"limits": map[string]any{"memory": 1 << 30}}, 200, &b)
	h.do("PATCH", path, map[string]any{"role": "x"}, 200, &b) // stays
	l, err := h.app.BotLimits.For(t.Context(), b.ID)
	if err != nil || b.Limits == nil || *l.Memory != 1<<30 || *l.Processes != 0 || *l.CPU != 0 {
		t.Fatalf("own %+v, together %+v", b.Limits, l)
	}
	if note := h.app.BotLimits.Note(t.Context(), b.ID); !strings.Contains(note, "1 GB of memory") || strings.Contains(note, "processes") {
		t.Fatal(note)
	}
	h.do("PATCH", path, map[string]any{"limits": map[string]any{}}, 200, &b)
	if got, err := h.app.BotLimits.For(t.Context(), b.ID); err != nil || *got.Memory != 2<<30 {
		t.Fatalf("%+v", got)
	}

	// What a limit did stands in the thread, and the bot learns it.
	if err := h.app.Engine.PostLimit(auth.WithBot(t.Context(), b.ID), b.ID, "limit_memory", "Too much.", "You took too much."); err != nil {
		t.Fatal(err)
	}
	items := string(h.do("GET", "/api/threads/"+b.ThreadID+"/items", nil, 200, nil))
	if !strings.Contains(items, "limit_memory") || !strings.Contains(items, "Too much.") || strings.Contains(items, "You took") {
		t.Fatal(items)
	}
}
