package api_test

import (
	"os"
	"path/filepath"
	"testing"

	"acorn/internal/domain"
	"acorn/internal/memory"
)

func TestSearchOverAllBots(t *testing.T) {
	h := newHarness(t, nil)
	ann, ben := h.createBot("Ann", nil), h.createBot("Ben", nil)
	for _, b := range []struct{ handle, file string }{{ann.Handle, "garden.md"}, {ben.Handle, "the garden.txt"}} {
		home, err := h.app.Files.EnsureHome(b.handle)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(home, b.file), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var f struct {
		Hits      []struct{ Root, Path, Name string }
		Truncated bool
	}
	h.do("GET", "/api/files/search?root=all&q=garden", nil, 200, &f)
	if len(f.Hits) != 2 || f.Hits[0].Root != "bot:"+ann.ID || f.Hits[0].Path != "/garden.md" || f.Hits[1].Root != "bot:"+ben.ID || f.Truncated {
		t.Fatalf("files %+v", f)
	}

	h.teach(ann.ID, "The garden has two apple trees")
	h.teach(ben.ID, "Water the garden on Friday")
	h.do("POST", "/api/memory-imports/save", map[string]any{"items": []map[string]any{{"text": "An apple a day"}}}, 201, nil)
	var m struct {
		Files   []memory.FoundFile
		HasMore bool
	}
	h.do("GET", "/api/memory-files/search?q=garden+apple", nil, 200, &m)
	if len(m.Files) != 1 || domain.Deref(m.Files[0].BotID) != ann.ID || m.HasMore {
		t.Fatalf("every word must be there: %+v", m)
	}
	h.do("GET", "/api/memory-files/search?q=apple+imported", nil, 200, &m)
	if len(m.Files) != 1 || m.Files[0].BotID != nil || !m.Files[0].Shared {
		t.Fatalf("a shared file is of no bot: %+v", m)
	}
	h.do("GET", "/api/memory-files/search?q=garden&limit=1", nil, 200, &m)
	if len(m.Files) != 1 || !m.HasMore {
		t.Fatalf("limit: %+v", m)
	}
	h.do("DELETE", "/api/bots/"+ann.ID, nil, 204, nil)
	h.do("GET", "/api/memory-files/search?q=garden", nil, 200, &m)
	if len(m.Files) != 1 || domain.Deref(m.Files[0].BotID) != ben.ID {
		t.Fatalf("a deleted bot's memory shows: %+v", m)
	}
}
