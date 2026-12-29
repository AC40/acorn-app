package api_test

import (
	"strings"
	"testing"

	"acorn/internal/memory"
)

func (h *harness) teach(botID, text string) memory.File {
	h.t.Helper()
	var f memory.File
	h.do("POST", "/api/bots/"+botID+"/memory/notes", map[string]any{"text": text}, 201, &f)
	return f
}

func (h *harness) memory(botID string) memory.Folder {
	h.t.Helper()
	var in memory.Folder
	h.do("GET", "/api/bots/"+botID+"/memory", nil, 200, &in)
	return in
}

func TestMemoryFilesOverHTTP(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	b := h.createBot("Fil", nil)
	if in := h.memory(b.ID); in.Files == nil || len(in.Files) != 0 || in.Used != 0 || in.Limit != memory.Limit {
		t.Fatalf("%+v", in)
	}
	h.teach(b.ID, "Likes green tea")
	f := h.teach(b.ID, "Has a dog")
	if f.Path != "/memories/notes.md" || f.Shared || !f.InPrompt || f.Content != "# Notes\n\n- Likes green tea\n- Has a dog\n" {
		t.Fatalf("%+v", f)
	}
	path := "/api/memory-files/" + f.ID
	h.do("PATCH", path, map[string]any{"content": "# Tea\n"}, 200, &f)
	if in := h.memory(b.ID); len(in.Files) != 1 || in.Files[0].Content != "# Tea\n" || in.Used == 0 || f.Content != "# Tea\n" {
		t.Fatalf("%+v", in)
	}
	h.do("PATCH", path, map[string]any{}, 400, nil)
	h.do("PATCH", path, map[string]any{"content": strings.Repeat("x", memory.MaxFile+1)}, 400, nil)
	h.do("DELETE", path, nil, 204, nil)
	h.do("DELETE", path, nil, 404, nil)
	h.do("PATCH", path, map[string]any{"content": "x"}, 404, nil)
	h.do("GET", "/api/bots/nobody/memory", nil, 404, nil)
	h.do("POST", "/api/bots/nobody/memory/notes", map[string]any{"text": "x"}, 404, nil)
	if len(h.deleted()) != 0 {
		t.Fatal("a deleted memory file is in the bin")
	}
}

func TestStorageFaultIsNoBadInput(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	b := h.createBot("Mem", nil)
	var e apiErr
	h.do("POST", "/api/bots/"+b.ID+"/memory/notes", map[string]any{"text": strings.Repeat("x", 4001)}, 400, &e)
	if e.Error.Message != "The text is too long (4001 characters, max 4000)." {
		t.Fatalf("%+v", e)
	}
	h.do("PATCH", "/api/devices/me", map[string]any{"timezone": "Mars/Olympus"}, 400, nil)
	for _, table := range []string{"memory_files", "settings"} {
		if _, err := h.app.Store.DB().Exec(`ALTER TABLE ` + table + ` RENAME TO ` + table + `_away`); err != nil {
			t.Fatal(err)
		}
	}
	for path, body := range map[string]map[string]any{
		"POST /api/bots/" + b.ID + "/memory/notes": {"text": "x"},
		"PATCH /api/devices/me":                    {"timezone": "Europe/Berlin"},
	} {
		method, path, _ := strings.Cut(path, " ")
		h.do(method, path, body, 500, &e)
		if strings.Contains(e.Error.Message, "table") {
			t.Fatalf("%s: %+v", path, e)
		}
	}
}
