package memory

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"acorn/internal/domain"
	"acorn/internal/store"
	"acorn/internal/store/storetest"
)

func openMemory(t *testing.T, sealer store.Sealer) (*Service, *store.Store, string) {
	t.Helper()
	file := storetest.File(t, filepath.Join(t.TempDir(), "a.db"))
	st, err := store.Open(t.Context(), file, sealer)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if err := st.CreateBot(t.Context(), domain.Bot{ID: "b", ThreadID: "th", Handle: "b", Name: "B", CreatedAt: domain.Now()}); err != nil {
		t.Fatal(err)
	}
	return New(st, nil), st, file
}

func TestAForgottenWordIsHiddenAlsoWhenTheWipeFails(t *testing.T) {
	s, _, file := openMemory(t, store.NewDevSealer())
	if _, err := s.Save(t.Context(), "b", domain.MemoryFact, "The code is walrus", "user"); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", "file:"+file+"?_pragma=busy_timeout(20000)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TRIGGER full BEFORE UPDATE ON memories BEGIN SELECT RAISE(ABORT, 'the disk is full'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ForgetEverywhere(t.Context(), Forget{BotID: "b", Words: []string{"walrus"}}); err == nil {
		t.Fatal("the wipe did not fail")
	}
	h, err := s.Hidden(t.Context(), "b")
	if got := h.Text(time.Time{}, "The code is walrus"); err != nil || got != "The code is "+Gone {
		t.Fatalf("%q %v", got, err)
	}
}

func TestNothingIsShownWhenTheForgottenWordsCannotBeRead(t *testing.T) {
	s, _, _ := openMemory(t, store.NewDevSealer())
	stopped, cancel := context.WithCancel(t.Context())
	cancel()
	h, err := s.Hidden(stopped, "b")
	if err == nil {
		t.Fatal("the words were read")
	}
	text := "walrus"
	it := domain.Item{ID: "i", Text: &text, Data: domain.MustJSON(text)}
	seen, changed := h.Look(it)
	list := h.Items([]domain.Item{it})
	if !changed || seen.Text != nil || seen.Data != nil || list[0].Text != nil || h.Text(time.Now(), text) != "" {
		t.Fatalf("%+v %+v %q", seen, list, h.Text(time.Now(), text))
	}
}
