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
	if m.ID != rep.ID || m.Source != domain.SourceUser || m.Over != "" || m.Kind != "core" || !strings.Contains(m.Past, "20 euros") {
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
