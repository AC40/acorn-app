package api_test

import (
	"testing"

	"acorn/internal/auth"
	"acorn/internal/domain"
)

func TestInstructionHistoryOverHTTP(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	b := h.createBot("Ann", map[string]any{"instructions": "one"})
	path := "/api/bots/" + b.ID
	h.do("PATCH", path, map[string]any{"instructions": "two"}, 200, nil)
	h.do("PATCH", path, map[string]any{"instructions": "two", "role": "x"}, 200, nil) // no new version
	// Another bot changes them.
	bob := h.createBot("Bob", nil)
	if _, err := h.app.Bots.Update(auth.WithBot(t.Context(), bob.ID), b.ID, domain.BotInput{Instructions: domain.Ptr("three")}); err != nil {
		t.Fatal(err)
	}
	var vs []domain.InstructionVersion
	h.do("GET", path+"/instructions/history", nil, 200, &vs)
	if len(vs) != 3 || vs[0].Text != "three" || vs[0].Author.Kind != "bot" || vs[0].Author.Name != "Bob" ||
		vs[1].Text != "two" || vs[1].Author.Kind != "user" || vs[1].Author.Name != "Test Mac" || vs[2].Text != "one" {
		t.Fatalf("history: %+v", vs)
	}
	var back domain.Bot
	h.do("POST", path+"/instructions/restore", map[string]any{"version": 1}, 200, &back)
	h.do("GET", path+"/instructions/history", nil, 200, &vs)
	if back.Instructions != "one" || len(vs) != 4 || vs[0].RestoredFrom == nil || *vs[0].RestoredFrom != 1 {
		t.Fatalf("restored: %q %+v", back.Instructions, vs[0])
	}
	h.do("POST", path+"/instructions/restore", map[string]any{"version": 99}, 404, nil)
	h.do("GET", "/api/bots/nobody/instructions/history", nil, 404, nil)
}
