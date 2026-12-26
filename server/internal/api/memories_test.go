package api_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"acorn/internal/domain"
	"acorn/internal/memory"
)

// The user looks over what a bot has learned, puts it right and has it
// forgotten.
func TestWhatWasLearnedLately(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	b := h.createBot("Ada", nil)
	ctx := context.Background()
	h.do("POST", "/api/bots/"+b.ID+"/memories", map[string]any{"content": "typed by hand"}, 201, nil)
	base, _ := h.app.Memory.Save(ctx, b.ID, "core", "The gym costs 20 euros", domain.SourceBot)
	rep, _ := h.app.Memory.Correct(ctx, base.ID, "The gym costs 25 euros", "Gym <info@gym.test>")
	_, _ = h.app.Memory.Save(ctx, b.ID, "", "The door code is 5093", domain.SourceBot)

	var l []memory.Learned
	h.do("GET", "/api/memories/recent?botId="+b.ID, nil, 200, &l)
	if len(l) != 3 || l[0].Content != "The door code is 5093" || l[0].Change != "new" || l[1].ID != rep.ID || l[1].SaidBy == "" ||
		l[1].Change != "changed" || l[1].Instead == nil || l[1].Instead.ID != base.ID {
		t.Fatalf("%+v", l)
	}
	h.do("GET", "/api/memories/recent?days=0", nil, 400, nil)
	h.do("GET", "/api/memories/recent?botId=nobody", nil, 404, nil)
	h.do("GET", "/api/memories/recent?limit=1", nil, 200, &l)
	if len(l) != 1 {
		t.Fatalf("%+v", l)
	}

	// The user puts the report right: one memory is left, with its past.
	var m domain.Memory
	h.do("PATCH", "/api/memories/"+rep.ID, map[string]any{"content": "The gym costs 27 euros"}, 200, &m)
	if m.ID != rep.ID || m.Source != domain.SourceUser || m.Over != "" || m.Kind != "core" || len(m.Past) != 1 || !strings.HasSuffix(m.Past[0].Text, ": The gym costs 20 euros") {
		t.Fatalf("%+v", m)
	}
	h.do("PATCH", "/api/memories/"+base.ID, map[string]any{"content": "x"}, 404, nil)

	// Forget, everywhere.
	note := filepath.Join(h.app.Files.HomeDir(b.Handle), "CLAUDE.md")
	if err := os.WriteFile(note, []byte("door 5093, bin Monday"), 0o600); err != nil {
		t.Fatal(err)
	}
	h.do("POST", "/api/bots/"+b.ID+"/forget", map[string]any{"words": []string{"x"}}, 400, nil)
	var done struct {
		Memories []domain.Memory
		Files    []string
	}
	h.do("POST", "/api/bots/"+b.ID+"/forget", map[string]any{"words": []string{"5093"}}, 200, &done)
	if len(done.Memories) != 1 || len(done.Files) != 1 || strings.Contains(done.Memories[0].Content, "5093") {
		t.Fatalf("%+v", done)
	}
	if s, _ := os.ReadFile(note); strings.Contains(string(s), "5093") {
		t.Fatal(string(s))
	}
}

// A fault of the server is not told as a mistake of the user, and the text of
// the fault stays in the log.
func TestStorageFaultIsNoBadInput(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	b := h.createBot("Mem", nil)
	var e apiErr
	h.do("POST", "/api/bots/"+b.ID+"/memories", map[string]any{"content": strings.Repeat("x", 4001)}, 400, &e)
	if e.Error.Message != "Memory is too long (4001 characters, max 4000)." {
		t.Fatalf("%+v", e)
	}
	h.do("POST", "/api/bots/"+b.ID+"/memories", map[string]any{"content": "x", "kind": "odd"}, 400, nil)
	h.do("PATCH", "/api/devices/me", map[string]any{"timezone": "Mars/Olympus"}, 400, nil)
	for _, table := range []string{"memories", "settings"} {
		if _, err := h.app.Store.DB().Exec(`ALTER TABLE ` + table + ` RENAME TO ` + table + `_away`); err != nil {
			t.Fatal(err)
		}
	}
	for path, body := range map[string]map[string]any{
		"POST /api/bots/" + b.ID + "/memories": {"content": "x"},
		"PATCH /api/devices/me":                {"timezone": "Europe/Berlin"},
	} {
		method, path, _ := strings.Cut(path, " ")
		h.do(method, path, body, 500, &e)
		if strings.Contains(e.Error.Message, "table") {
			t.Fatalf("%s: %+v", path, e)
		}
	}
}

func TestMemoriesOverHTTP(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	b := h.createBot("Fil", nil)
	var m domain.Memory
	h.do("POST", "/api/bots/"+b.ID+"/memories", map[string]any{"content": "Likes green tea", "kind": "core"}, 201, &m)
	var ms []domain.Memory
	h.do("GET", "/api/bots/"+b.ID+"/memories?q=tea", nil, 200, &ms)
	if len(ms) != 1 {
		t.Fatalf("memories %+v", ms)
	}
	h.do("PATCH", "/api/memories/"+m.ID, map[string]any{"pinned": true}, 200, &m)
	if !m.Pinned {
		t.Fatal("not pinned")
	}
	h.do("DELETE", "/api/memories/"+m.ID, nil, 204, nil)
}

func TestMemoryReachOverHTTP(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	b := h.createBot("Ann", nil)
	for range 4 {
		h.do("POST", "/api/bots/"+b.ID+"/memories", map[string]any{"content": strings.Repeat("x", 3900), "kind": "core"}, 201, nil)
	}
	var r memory.Reach
	h.do("GET", "/api/bots/"+b.ID+"/memory-reach", nil, 200, &r)
	if len(r.Always) != 3 || len(r.LeftOut) != 1 || r.LeftOut[0].Content == "" || r.LeftOut[0].Size < 3900 || r.Budget != memory.Budget {
		t.Fatalf("reach %+v", r)
	}
	rev, _ := h.app.Memory.Revision(t.Context(), b.ID)
	h.do("PATCH", "/api/memories/"+r.LeftOut[0].ID, map[string]any{"kind": "fact"}, 200, nil)
	h.do("GET", "/api/bots/"+b.ID+"/memory-reach", nil, 200, &r)
	after, err := h.app.Memory.Revision(t.Context(), b.ID)
	if err != nil || len(r.LeftOut) != 0 || r.SearchOnly != 1 || after == rev {
		t.Fatalf("after: %+v", r)
	}
}
