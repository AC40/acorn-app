package api_test

import (
	"strings"
	"testing"

	"acorn/internal/domain"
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
	var saved []domain.Memory
	h.do("POST", "/api/memory-imports/save", map[string]any{"botId": b.ID, "items": list.Items[:1]}, 201, &saved)
	if len(saved) != 1 || saved[0].Source != "imported" || *saved[0].BotID != b.ID {
		t.Fatalf("%+v", saved)
	}
	h.do("POST", "/api/memory-imports", map[string]any{"text": "- lives in oldtown", "botId": b.ID}, 200, &list)
	if list.Items[0].Known != "Lives in Oldtown" {
		t.Fatalf("%+v", list)
	}
	// The user saved it: it is not "what the bot learned lately".
	if got := h.do("GET", "/api/memories/recent?botId="+b.ID, nil, 200, nil); strings.Contains(string(got), "Oldtown") {
		t.Fatalf("%s", got)
	}
	h.do("POST", "/api/memory-imports/save", map[string]any{"items": []map[string]any{{"text": "Likes tea"}}}, 201, &saved)
	if saved[0].BotID != nil {
		t.Fatalf("%+v", saved)
	}
	h.do("POST", "/api/memory-imports", map[string]any{"text": ""}, 400, nil)
	h.do("POST", "/api/memory-imports", map[string]any{"text": "x", "botId": "nobody"}, 404, nil)
	h.do("POST", "/api/memory-imports/save", map[string]any{"items": []any{}}, 400, nil)
}
