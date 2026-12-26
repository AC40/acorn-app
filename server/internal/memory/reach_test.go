package memory

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"acorn/internal/domain"
	"acorn/internal/store"
	"acorn/internal/store/storetest"
)

func TestReach(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, storetest.File(t, filepath.Join(t.TempDir(), "a.db")), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	s := New(st, nil)
	save := func(bot string, kind domain.MemoryKind, text string) domain.Memory {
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

	revision := func(bot string) string {
		t.Helper()
		rev, err := s.Revision(ctx, bot)
		if err != nil {
			t.Fatal(err)
		}
		return rev
	}
	rev := revision("b")
	save("b", domain.MemoryFact, "only searched")
	if revision("b") != rev {
		t.Error("a fact opens the session again")
	}
	if err := s.UserForgets(ctx, long[0].ID); err != nil {
		t.Fatal(err)
	}
	if revision("b") == rev || revision("other") == "/" {
		t.Error("a shared core memory does not reach the bots")
	}

	// Without the database, nobody may think that the bot has the change.
	st.Close()
	if err := s.userChanged(ctx, long[0], domain.Memory{}); err == nil {
		t.Error("a change that was not kept looks kept")
	}
	if _, err := s.Revision(ctx, "b"); err == nil {
		t.Error("a revision that cannot be read looks read")
	}
	if _, err := s.WithReports(ctx, long); err == nil {
		t.Error("the newer reports are missing without a word")
	}
}
