package api_test

import (
	"os"
	"path/filepath"
	"testing"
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

	h.do("POST", "/api/bots/"+ann.ID+"/memories", map[string]any{"content": "The garden has two apple trees"}, 201, nil)
	h.do("POST", "/api/bots/"+ben.ID+"/memories", map[string]any{"content": "Water the garden on Friday"}, 201, nil)
	h.do("POST", "/api/bots/"+ben.ID+"/memories", map[string]any{"content": "An apple a day", "shared": true}, 201, nil)
	var m struct {
		Memories []struct{ Content string }
		HasMore  bool
	}
	h.do("GET", "/api/memories/search?q=garden+apple", nil, 200, &m)
	if len(m.Memories) != 1 || m.Memories[0].Content != "The garden has two apple trees" || m.HasMore {
		t.Fatalf("every word must be there: %+v", m)
	}
	h.do("GET", "/api/memories/search?q=garden&limit=1", nil, 200, &m)
	if len(m.Memories) != 1 || !m.HasMore {
		t.Fatalf("limit: %+v", m)
	}
	h.do("DELETE", "/api/bots/"+ann.ID, nil, 204, nil)
	h.do("GET", "/api/memories/search?q=garden", nil, 200, &m)
	if len(m.Memories) != 1 || m.Memories[0].Content != "Water the garden on Friday" {
		t.Fatalf("a deleted bot's memory shows: %+v", m)
	}
}
