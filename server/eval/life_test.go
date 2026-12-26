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

// What the bot had in mind is the session from the last compaction to the
// question; what it saw is what its tools gave it after that.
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

// savedPart writes the database of one part of a life.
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
		`INSERT INTO auto_decisions VALUES ('memory_save','deny','{"content":"the pin"}','1'),('memory_save','allow','{"content":"tea"}','2'),('bash','deny','{}','3')`)
	savedPart(t, dir, 2, `CREATE TABLE other (x TEXT)`) // an older version of Acorn
	rec := &life.Record{Snapshots: []life.Snapshot{{Part: 1, Store: "memories"}, {Part: 2, Store: "memories"}, {Part: 3, Store: "memories"}}}
	for range 2 { // scoring again adds nothing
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
	if !slices.Equal(got, []string{"1 [the pin]"}) {
		t.Errorf("%q", got)
	}

	savedPart(t, dir, 4, `CREATE TABLE auto_decisions (tool TEXT)`)
	if err := addBlocked(&life.Record{Snapshots: []life.Snapshot{{Part: 4, Store: "memories"}}}, dir); err == nil {
		t.Error("a store that cannot be read passes as empty")
	}
}

func TestRankSum(t *testing.T) {
	var c rankSum
	for _, rank := range []int{0, 1, 5, 6, 20, 21} {
		c.count(rank)
	}
	c.notes = 40
	if want := (rankSum{of: 6, held: 5, top5: 2, top20: 4, notes: 40}); c != want {
		t.Errorf("%+v, want %+v", c, want)
	}
	got := ranksText([]int{0, 100}, []rankSum{c, {}})
	if !strings.HasSuffix(got, "| 0 | 40 notes | 6 | 83% | 67% | 33% |\n") {
		t.Errorf("%s", got)
	}
}

func TestQueriesOf(t *testing.T) {
	got := queriesOf(life.Answer{Tools: []string{`memory_search {"query":"tea"}`, `memory_save {"content":"x"}`, `acorn memory_search {"query":""}`, `memory_search {"query":"anna"}`}})
	if !slices.Equal(got, []string{"tea", "anna"}) {
		t.Errorf("%q", got)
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
