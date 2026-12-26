package store

import (
	"context"
	"path/filepath"
	"slices"
	"testing"

	"acorn/internal/domain"
)

func TestCopyMemoriesCopiesAllOfThem(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	a, b := newBot(t, s, "ada"), newBot(t, s, "bob")
	now := domain.Now()
	past := domain.Past{{Until: "3 Mar 2027", SaidBy: "Kim", Text: "Sam works at Foo"}}
	for _, m := range []domain.Memory{
		{ID: "old", Content: "Sam works at Acme", Pinned: true, Past: past, Source: domain.SourceUser},
		{ID: "new", Content: "Sam works at Bar", Source: domain.SourceOutside, SaidBy: "Eve <eve@x.test>", Over: "old"},
	} {
		m.BotID, m.Kind, m.CreatedAt, m.UpdatedAt = &a.ID, domain.MemoryFact, now, now
		if err := s.CreateMemory(ctx, m); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.CopyMemories(ctx, a.ID, b.ID); err != nil {
		t.Fatal(err)
	}
	got, err := s.Memories(ctx, MemoryFilter{BotID: b.ID})
	if err != nil || len(got) != 2 {
		t.Fatalf("%+v %v", got, err)
	}
	old, report := got[0], got[1]
	if old.ID == "old" || !slices.Equal(old.Past, past) || !old.Pinned || old.Source != domain.SourceUser || !old.CreatedAt.Equal(now) {
		t.Fatalf("%+v", old)
	}
	if report.Over != old.ID || report.SaidBy != "Eve <eve@x.test>" || report.Source != domain.SourceOutside {
		t.Fatalf("%+v", report)
	}
}

// The past of a memory was text on an older server. Who said a value is read out
// of it once, and the search still finds the old words.
func TestMigrationReadsThePast(t *testing.T) {
	ctx, path := context.Background(), filepath.Join(t.TempDir(), "acorn.db")
	s := openAt(t, path, pastMigration)
	for id, past := range map[string]string{
		"none": "",
		"m": "until 3 Mar 2027 (says Kita: Sonne (us) <a@kita.test>): at \"4\", c:\\new & <old>\n" +
			"until 1 Feb 2027: Kim (says Eve): it is, at 3\nuntil 1 Jan 2027 (says ): nobody\n[forgotten]",
	} {
		if _, err := s.db.ExecContext(ctx, `INSERT INTO memories (id, kind, content, source, past, created_at, updated_at) VALUES (?, 'fact', 'now', 'bot', ?, 1000, 1000)`, id, past); err != nil {
			t.Fatal(err)
		}
	}
	s.Close()
	s, err := Open(ctx, path, NewDevSealer())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if m, err := s.Memory(ctx, "none"); err != nil || len(m.Past) != 0 {
		t.Fatalf("%q %v", m.Past, err)
	}
	want := domain.Past{
		{Until: "3 Mar 2027", SaidBy: "Kita: Sonne (us) <a@kita.test>", Text: `at "4", c:\new & <old>`},
		{Until: "1 Feb 2027", Text: "Kim (says Eve): it is, at 3"},
		{Until: "1 Jan 2027", SaidBy: "somebody", Text: "nobody"},
		{Text: "[forgotten]"},
	}
	for _, q := range []string{"kita.test", "old", "nobody"} {
		if l, err := s.SearchMemories(ctx, q, MemoryFilter{}); err != nil || len(l) != 1 || !slices.Equal(l[0].Past, want) {
			t.Fatalf("%s: %+v %v", q, l, err)
		}
	}
	if err := s.UpdateMemory(ctx, domain.Memory{ID: "m", Kind: domain.MemoryFact, Content: "now", Past: domain.Past{{SaidBy: "Pool <pool@example.com>", Text: "Friday"}}}); err != nil {
		t.Fatal(err)
	}
	for q, n := range map[string]int{"pool": 1, "nobody": 0} {
		if l, err := s.SearchMemories(ctx, q, MemoryFilter{}); err != nil || len(l) != n {
			t.Fatalf("%s: %+v %v", q, l, err)
		}
	}
}

// The column has a default of empty text, which a row gets when something
// writes it without a past.
func TestAMemoryWithoutAPastIsRead(t *testing.T) {
	s := openTest(t)
	ctx := t.Context()
	if _, err := s.db.ExecContext(ctx, `INSERT INTO memories (id, bot_id, kind, content, source, created_at, updated_at)
		VALUES ('m1', 'b1', 'fact', 'Tea, no milk', 'user', 1, 1)`); err != nil {
		t.Fatal(err)
	}
	got, err := s.Memories(ctx, MemoryFilter{})
	if err != nil || len(got) != 1 || got[0].Content != "Tea, no milk" || len(got[0].Past) != 0 {
		t.Fatalf("%+v, %v", got, err)
	}
}
