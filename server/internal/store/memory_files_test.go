package store

import (
	"errors"
	"path/filepath"
	"testing"

	"acorn/internal/domain"
)

func TestTheOldMemoriesBecomeFiles(t *testing.T) {
	ctx, path := t.Context(), filepath.Join(t.TempDir(), "acorn.db")
	old := openAt(t, path, memoryFilesMigration)
	ada, bob, eve := newBot(t, old, "ada"), newBot(t, old, "bob"), newBot(t, old, "eve")
	const day = 24 * 3600 * 1000
	for _, m := range []struct {
		id              string
		bot             any
		content, source string
		saidBy          any
		created         int
		updated         int
		deleted         any
	}{
		{"3", ada.ID, "Swims on Friday", "outside", "Pool <pool@example.com>", 3, 20 * day, nil},
		{"1", ada.ID, " Likes tea\r\nwith milk\nand sugar\n", "user", "", 1, 1, nil},
		{"2", ada.ID, "Has a cat", "bot", "Somebody else", 2, 2, nil},
		{"4", ada.ID, "Hates tea", "user", "", 1, 1, 5},
		{"5", nil, "The office is in Oldtown", "imported", "", 1, 1, nil},
		{"6", nil, "The office opens at 8", "outside", "", 2, 10 * day, nil},
		{"7", eve.ID, "Gone", "user", "", 1, 1, 5},
	} {
		if _, err := old.db.ExecContext(ctx, `INSERT INTO memories (id, bot_id, kind, content, source, said_by, created_at, updated_at, deleted_at) VALUES (?, ?, 'fact', ?, ?, ?, ?, ?, ?)`,
			m.id, m.bot, m.content, m.source, m.saidBy, m.created, m.updated, m.deleted); err != nil {
			t.Fatal(err)
		}
	}
	for id, match := range map[string]string{"save": `{"tool":"memory_save"}`, "all": `{"server":"acorn","tool":"memory_*"}`, "other": `{"tool":"mail_send"}`} {
		if _, err := old.db.ExecContext(ctx, `INSERT INTO approval_rules (id, match, action, created_at) VALUES (?, ?, 'allow', 1)`, id, match); err != nil {
			t.Fatal(err)
		}
	}
	old.Close()
	s, err := Open(ctx, path, NewDevSealer())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	const shared = "# Notes\n\n- The office is in Oldtown\n- The office opens at 8 (says somebody, 1970-01-11)\n"
	files, err := s.MemoryFiles(ctx, ada.ID)
	if err != nil || len(files) != 2 {
		t.Fatalf("%+v %v", files, err)
	}
	if own := files[0]; own.Path != "notes.md" || domain.Deref(own.BotID) != ada.ID || own.UpdatedAt.UnixMilli() != 20*day ||
		own.Content != "# Notes\n\n- Likes tea with milk and sugar\n- Has a cat\n- Swims on Friday (says Pool <pool@example.com>, 1970-01-21)\n" {
		t.Errorf("%+v", own)
	}
	if files[1].BotID != nil || files[1].Path != "notes.md" || files[1].Content != shared {
		t.Errorf("%+v", files[1])
	}
	for _, b := range []domain.Bot{bob, eve} {
		if files, err := s.MemoryFiles(ctx, b.ID); err != nil || len(files) != 1 || files[0].BotID != nil {
			t.Errorf("%s: %+v %v", b.Name, files, err)
		}
	}
	for id, want := range map[string]string{"save": "memory", "all": "memory", "other": "mail_send"} {
		if r, err := s.Rule(ctx, id); err != nil || r.Match.Tool != want {
			t.Errorf("rule %s: %+v %v", id, r, err)
		}
	}
	if left, err := list(ctx, s.db, scanText, `SELECT name FROM sqlite_schema WHERE name LIKE 'memories%'`); err != nil || len(left) != 0 {
		t.Errorf("left: %v %v", left, err)
	}
}

func TestAMemoryFileChangesOnlyFromWhatItWas(t *testing.T) {
	s, ctx := openTest(t), t.Context()
	ada := newBot(t, s, "ada")
	file := func(id, path, content string) *domain.MemoryFile {
		return &domain.MemoryFile{ID: id, BotID: &ada.ID, Path: path, Content: content, CreatedAt: domain.Now(), UpdatedAt: domain.Now()}
	}
	change := func(was, now *domain.MemoryFile) error {
		return s.ChangeMemoryFiles(ctx, []MemoryChange{{Was: was, Now: now}})
	}
	a := file("a", "a.md", "one")
	if err := change(nil, a); err != nil {
		t.Fatal(err)
	}
	stale := file("a", "a.md", "zero")
	for name, err := range map[string]error{
		"a second file at the path": change(nil, file("b", "a.md", "two")),
		"a write over a newer text": change(stale, file("a", "a.md", "two")),
		"a delete of a newer text":  change(stale, nil),
		"half of two changes":       s.ChangeMemoryFiles(ctx, []MemoryChange{{Was: a, Now: file("a", "a.md", "two")}, {Was: stale}}),
	} {
		if !errors.Is(err, ErrConflict) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if f, err := s.MemoryFile(ctx, "a"); err != nil || f.Content != "one" {
		t.Fatalf("%+v %v", f, err)
	}
	moved := file("a", "b.md", "one")
	if err := change(a, moved); err != nil {
		t.Fatal(err)
	}
	if err := change(moved, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.MemoryFile(ctx, "a"); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
}

func TestCopiedMemoryIsTheCopysOwn(t *testing.T) {
	s, ctx := openTest(t), t.Context()
	ada, bob := newBot(t, s, "ada"), newBot(t, s, "bob")
	for _, f := range []*domain.MemoryFile{{ID: "own", BotID: &ada.ID, Path: "a/b.md", Content: "x"}, {ID: "shared", Path: "team.md", Content: "y"}} {
		if err := s.ChangeMemoryFiles(ctx, []MemoryChange{{Now: f}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.CopyMemoryFiles(ctx, ada.ID, bob.ID); err != nil {
		t.Fatal(err)
	}
	files, err := s.MemoryFiles(ctx, bob.ID)
	if err != nil || len(files) != 2 || files[0].ID == "own" || files[0].Path != "a/b.md" || files[0].Content != "x" || files[1].ID != "shared" {
		t.Fatalf("%+v %v", files, err)
	}
}
