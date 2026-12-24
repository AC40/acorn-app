package memory

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"acorn/internal/domain"
	"acorn/internal/store"
)

func TestReach(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "a.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	s := New(st)
	save := func(bot, kind, text string) domain.Memory {
		t.Helper()
		m, err := s.Save(ctx, bot, kind, text, "user")
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	// A pinned memory far behind 250 facts still counts.
	old := save("b", domain.MemoryFact, "old and pinned")
	yes := true
	if _, err := s.Update(ctx, old.ID, nil, &yes, nil); err != nil {
		t.Fatal(err)
	}
	for i := range 250 {
		save("b", domain.MemoryFact, fmt.Sprint("fact ", i))
	}
	small := save("b", domain.MemoryCore, "small")
	var long []domain.Memory
	for range 4 {
		long = append(long, save("", domain.MemoryCore, strings.Repeat("x", 3900)))
	}
	save("other", domain.MemoryCore, "of another bot")

	r, err := s.Reach(ctx, "b")
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Always) != 5 || r.Always[0] != old.ID || len(r.LeftOut) != 1 || r.LeftOut[0].ID != long[0].ID || r.SearchOnly != 250 {
		t.Fatalf("reach: %d always, left out %d, search %d", len(r.Always), len(r.LeftOut), r.SearchOnly)
	}
	p, err := s.PromptSection(ctx, "b")
	if err != nil {
		t.Fatal(err)
	}
	// What the app says is what the prompt holds.
	for _, id := range r.Always {
		if !strings.Contains(p, id) {
			t.Errorf("%s is not in the prompt", id)
		}
	}
	if strings.Contains(p, long[0].ID) || !strings.Contains(p, small.ID) || strings.Contains(p, "another bot") || !strings.Contains(p, "memory_search") {
		t.Error("the prompt differs from the reach")
	}
	if r.Used > r.Budget || r.Used != len(p)-len("## What you remember\n\n")-len("- … more memories exist; use memory_search.\n") {
		t.Errorf("used %d, prompt %d", r.Used, len(p))
	}

	rev := s.Revision(ctx, "b")
	s.UserChanged(ctx, domain.Memory{}, save("b", domain.MemoryFact, "only searched"))
	if s.Revision(ctx, "b") != rev {
		t.Error("a fact opens the session again")
	}
	s.UserChanged(ctx, long[0], domain.Memory{})
	if s.Revision(ctx, "b") == rev || s.Revision(ctx, "other") == "/" {
		t.Error("a shared core memory does not reach the bots")
	}
}
