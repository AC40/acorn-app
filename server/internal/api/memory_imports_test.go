package api_test

import (
	"testing"

	"acorn/internal/memory"
)

func TestMemoryImportAPI(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	b := h.createBot("Pip", nil)
	var list memory.ImportList
	h.do("POST", "/api/memory-imports", map[string]any{"text": "- Lives in Oldtown\n- My password is hunter2", "botId": b.ID}, 200, &list)
	if len(list.Items) != 2 || list.Prose || list.Items[0].Secret || !list.Items[1].Secret {
		t.Fatalf("%+v", list)
	}
	var saved memory.File
	h.do("POST", "/api/memory-imports/save", map[string]any{"botId": b.ID, "items": list.Items[:1]}, 201, &saved)
	if saved.Path != "/memories/imported.md" || saved.Content != "# From another assistant\n\n- Lives in Oldtown\n" {
		t.Fatalf("%+v", saved)
	}
	h.do("POST", "/api/memory-imports", map[string]any{"text": "- lives in oldtown", "botId": b.ID}, 200, &list)
	if list.Items[0].Known != "Lives in Oldtown" {
		t.Fatalf("%+v", list)
	}
	h.do("POST", "/api/memory-imports/save", map[string]any{"items": []map[string]any{{"text": "Likes tea"}}}, 201, &saved)
	if !saved.Shared || saved.Path != "/memories/shared/imported.md" {
		t.Fatalf("%+v", saved)
	}
	h.do("POST", "/api/memory-imports", map[string]any{"text": ""}, 400, nil)
	h.do("POST", "/api/memory-imports", map[string]any{"text": "x", "botId": "nobody"}, 404, nil)
	h.do("POST", "/api/memory-imports/save", map[string]any{"items": []any{}}, 400, nil)
}
