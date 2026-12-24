package files

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSearch(t *testing.T) {
	m := New(t.TempDir())
	home, err := m.EnsureHome("ann")
	if err != nil {
		t.Fatal(err)
	}
	put := func(p, s string) {
		_ = os.MkdirAll(filepath.Dir(filepath.Join(home, p)), 0o755)
		if err := os.WriteFile(filepath.Join(home, p), []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	put("work/Report March.md", "Numbers\nThe Budget is 40 €")
	put("work/deep/a/report.txt", "x")
	put("notes.md", "see the budget")
	put("bin.dat", "budget\x00\x01")
	put("node_modules/report.js", "budget")
	outside := filepath.Join(t.TempDir(), "report-secret.md")
	_ = os.WriteFile(outside, []byte("budget"), 0o600)
	_ = os.Symlink(outside, filepath.Join(home, "report-link.md"))
	_ = os.WriteFile(filepath.Join(m.SharedDir(), "shared report.md"), []byte("s"), 0o644)

	root := m.BotRoot("ann")
	find := func(q SearchQuery) string {
		t.Helper()
		r, err := root.Search(context.Background(), q)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, h := range r.Hits {
			out = append(out, h.Path)
		}
		return strings.Join(out, "|")
	}
	got := find(SearchQuery{Text: "report"})
	if !strings.HasPrefix(got, "/work/deep/a/report.txt|") || !strings.Contains(got, "/work/Report March.md") {
		t.Errorf("names: %s", got)
	}
	if strings.Contains(got, "node_modules") || strings.Contains(got, "report-link") {
		t.Errorf("shows what it must not: %s", got)
	}
	if got := find(SearchQuery{Text: "work march"}); got != "/work/Report March.md" {
		t.Errorf("words over the path: %s", got)
	}
	if got := find(SearchQuery{Text: "budget"}); got != "" {
		t.Errorf("text without asking: %s", got)
	}
	r, _ := root.Search(context.Background(), SearchQuery{Text: "budget", Contents: true})
	if len(r.Hits) != 2 {
		t.Fatalf("text: %+v", r.Hits)
	}
	for _, h := range r.Hits {
		if h.Path == "/work/Report March.md" && (h.Line != 2 || h.Snippet != "The Budget is 40 €") {
			t.Errorf("line: %+v", h)
		}
	}
	if _, err := root.Search(context.Background(), SearchQuery{Text: "x", Path: "/../../.."}); err != nil {
		t.Errorf("the path is cleaned to the root: %v", err)
	}
}
