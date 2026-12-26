package api_test

import (
	"slices"
	"strings"
	"testing"
)

func TestFeatures(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	var s struct{ Off []string }
	h.do("GET", "/api/features", nil, 200, &s)
	if s.Off == nil || len(s.Off) != 0 {
		t.Fatalf("%+v", s)
	}
	h.do("PATCH", "/api/features", map[string]bool{"files": false}, 400, nil)
	h.do("PATCH", "/api/features", map[string]bool{"tasks": false, "voice": false, "meetings": false, "routines": false}, 200, &s)
	h.do("PATCH", "/api/features", map[string]bool{"routines": true}, 200, &s)
	if !slices.Equal(s.Off, []string{"meetings", "tasks", "voice"}) {
		t.Fatalf("%+v", s)
	}
	h.do("GET", "/api/features", nil, 200, &s)
	if len(s.Off) != 3 {
		t.Fatalf("%+v", s)
	}
	b := h.createBot("Ada", nil)
	if got := h.do("POST", "/api/tasks", map[string]any{"botId": b.ID, "prompt": "x"}, 409, nil); !strings.Contains(string(got), "feature_off") {
		t.Fatalf("%s", got)
	}
	for _, path := range []string{"/api/voice/transcribe", "/api/voice/speech", "/api/threads/" + b.ThreadID + "/voice"} {
		if got := h.do("POST", path, map[string]any{"text": "x"}, 409, nil); !strings.Contains(string(got), "feature_off") {
			t.Fatalf("%s: %s", path, got)
		}
	}
	if got := h.do("POST", "/api/meetings", map[string]any{"url": "https://meet.google.com/abc-defg-hij"}, 409, nil); !strings.Contains(string(got), "feature_off") {
		t.Fatalf("%s", got)
	}
}
