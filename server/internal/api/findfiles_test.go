package api_test

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFindFiles(t *testing.T) {
	h := newHarness(t, nil)
	b := h.createBot("Ada", nil)
	home, err := h.app.Files.EnsureHome(b.Handle)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "notes.md"), []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	var out struct {
		Files []struct {
			Path, Root string
			File       struct{ Path string }
			Line       int
		}
	}
	h.do("POST", "/api/files/find", map[string]any{"botId": b.ID, "paths": []string{"notes.md:4", "nope.md", home + "/notes.md", "/etc/passwd"}}, 200, &out)
	if len(out.Files) != 2 || out.Files[0].Line != 4 || out.Files[0].Root != "bot:"+b.ID || out.Files[0].File.Path != "/notes.md" || out.Files[0].Path != "notes.md:4" {
		t.Fatalf("%+v", out)
	}
	h.do("POST", "/api/files/find", map[string]any{"botId": "nobody", "paths": []string{"a"}}, 404, nil)
}
