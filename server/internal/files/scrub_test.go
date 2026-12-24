package files

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func scrubber(word string) func(string) (string, bool) {
	return func(s string) (string, bool) {
		return strings.ReplaceAll(s, word, "[forgotten]"), strings.Contains(s, word)
	}
}

func put(t *testing.T, p, s string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
		t.Fatal(err)
	}
}

func got(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestScrubHomeLeavesRepositoriesAndMany(t *testing.T) {
	m := New(t.TempDir())
	home := m.HomeDir("ada")
	put(t, filepath.Join(home, "notes.md"), "door 5093")
	put(t, filepath.Join(home, "repo", "docs", "README.md"), "port 5093")
	put(t, filepath.Join(home, "repo", ".git", "HEAD"), "x")
	changed, left := m.ScrubHome("ada", false, scrubber("5093"))
	if fmt.Sprint(changed, left) != "[notes.md] [repo/docs/README.md]" || got(t, filepath.Join(home, "repo", "docs", "README.md")) != "port 5093" {
		t.Fatal(changed, left)
	}
	if fi, _ := os.Stat(filepath.Join(home, "notes.md")); fi.Mode().Perm() != 0o600 {
		t.Fatal(fi.Mode())
	}

	for i := range scrubMost + 1 {
		put(t, filepath.Join(home, fmt.Sprintf("n%d.md", i)), "Berlin")
	}
	if changed, left = m.ScrubHome("ada", false, scrubber("Berlin")); len(changed) != 0 || len(left) != scrubMost+1 {
		t.Fatal(changed, left)
	}
	if changed, left = m.ScrubHome("ada", true, scrubber("Berlin")); len(changed) != scrubMost+1 || len(left) != 0 {
		t.Fatal(changed, left)
	}
}

func TestScrubSessionsKeepsJSONAndSettings(t *testing.T) {
	m := New(t.TempDir())
	dir := filepath.Join(m.BotDir("ada"), "agent-private", ".claude")
	session, settings := filepath.Join(dir, "projects", "s.jsonl"), filepath.Join(dir, "settings.json")
	put(t, session, `{"code":5093,"t":"a"}`+"\n"+`{"t":"Zo\u00eb is here"}`+"\n"+`{"t":"door 5093"}`+"\n"+`{"t":"\u00fc", "n":1}`+"\n")
	put(t, settings, `{"port":"5093"}`)
	if left := m.ScrubSessions("ada", func(s string) (string, bool) {
		a, x := scrubber("5093")(s)
		b, y := scrubber("Zoë")(a)
		return b, x || y
	}); left != 0 {
		t.Fatal(left)
	}
	lines := strings.Split(strings.TrimSpace(got(t, session)), "\n")
	if len(lines) != 4 || lines[3] != `{"t":"\u00fc", "n":1}` {
		t.Fatal(lines)
	}
	for _, l := range lines {
		if !json.Valid([]byte(l)) || strings.Contains(l, "5093") || strings.Contains(l, "Zo") {
			t.Fatal(l)
		}
	}
	if got(t, settings) != `{"port":"5093"}` {
		t.Fatal("settings were changed")
	}
}
