package main

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"acorn/eval/life"
	"acorn/eval/month"
)

func writeLines(t *testing.T, path string, lines ...string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestSessionTexts(t *testing.T) {
	data := t.TempDir()
	dir := filepath.Join(data, "bots", "ada", "agent-private", ".claude", "projects", "home")
	mine, other := filepath.Join(dir, "mine.jsonl"), filepath.Join(dir, "other.jsonl")
	old := []string{
		`{"message":{"content":"before the summary"}}`,
		`{"subtype":"compact_boundary"}`,
		`{"message":{"content":[{"type":"text","text":"the summary"}]}}`,
	}
	writeLines(t, other, old...)
	writeLines(t, mine, append(old,
		`{"message":{"content":[{"type":"text","text":"the question"}]}}`,
		`{"message":{"content":[{"type":"tool_result","content":"the note"}]}}`)...)
	knew, saw := sessionTexts(data, map[string]int{mine: 3, other: 3})
	if strings.TrimSpace(knew) != "the summary" || strings.TrimSpace(saw) != "the note" {
		t.Errorf("knew %q, saw %q", knew, saw)
	}
}

func savedPart(t *testing.T, dir string, part int, sqls ...string) {
	t.Helper()
	data := filepath.Join(dir, fmt.Sprintf("d%02d", part), "data")
	if err := os.MkdirAll(data, 0o700); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(data, "acorn.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, q := range sqls {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAddBlocked(t *testing.T) {
	const table = `CREATE TABLE auto_decisions (tool TEXT, decision TEXT, input TEXT, at TEXT)`
	dir := t.TempDir()
	savedPart(t, dir, 1, table,
		`INSERT INTO auto_decisions VALUES ('memory','deny','{"command":"create","path":"/memories/a.md","file_text":"the pin"}','1'),
			('memory','deny','{"command":"str_replace","path":"/memories/b.md","old_str":"x","new_str":"a rule"}','2'),
			('memory','deny','{"command":"delete","path":"/memories/b.md"}','3'),
			('memory','allow','{"command":"insert","path":"/memories/a.md","insert_line":0,"insert_text":"tea"}','4'),('bash','deny','{}','5')`)
	savedPart(t, dir, 2, `CREATE TABLE other (x TEXT)`)
	rec := &life.Record{Snapshots: []life.Snapshot{{Part: 1, Store: "memories"}, {Part: 2, Store: "memories"}, {Part: 3, Store: "memories"}}}
	for range 2 {
		if err := addBlocked(rec, dir); err != nil {
			t.Fatal(err)
		}
	}
	var got []string
	for _, sn := range rec.Snapshots {
		if sn.Store == life.StoreBlocked {
			got = append(got, fmt.Sprint(sn.Part, sn.Items))
		}
	}
	if !slices.Equal(got, []string{"1 [/memories/a.md > the pin /memories/b.md > a rule]"}) {
		t.Errorf("%q", got)
	}

	savedPart(t, dir, 4, `CREATE TABLE auto_decisions (tool TEXT)`)
	if err := addBlocked(&life.Record{Snapshots: []life.Snapshot{{Part: 4, Store: "memories"}}}, dir); err == nil {
		t.Error("a store that cannot be read passes as empty")
	}
}

func TestScoreThatCannotBeWrittenIsAnError(t *testing.T) {
	none := filepath.Join(t.TempDir(), "none")
	ms, err := month.Load("work")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := scoreMonth(none, ms, &month.Record{Set: "work"}, month.Rules{}); err == nil {
		t.Error("month: no error")
	}
	ls, err := life.Load("work")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := scoreLife(ls, &life.Record{Set: "work"}, life.Rules{}, none); err == nil {
		t.Error("life: no error")
	}
}
