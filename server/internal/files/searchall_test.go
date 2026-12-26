package files

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSearchAll(t *testing.T) {
	m := New(t.TempDir())
	var roots []NamedRoot
	for _, h := range []string{"ann", "ben"} {
		if _, err := m.EnsureHome(h); err != nil {
			t.Fatal(err)
		}
		roots = append(roots, NamedRoot{"bot:" + h, m.BotRoot(h)})
	}
	roots = append(roots, NamedRoot{"shared", m.SharedRoot()}, NamedRoot{"bot:new", m.BotRoot("new")})
	put := func(p string) {
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	put(filepath.Join(m.HomeDir("ann"), "old budget.md"))
	put(filepath.Join(m.HomeDir("ann"), ".agent/budget.json"))
	put(filepath.Join(m.HomeDir("ben"), "budget.csv"))
	put(filepath.Join(m.SharedDir(), "budget 2027.md"))
	find := func(limit int) (string, bool) {
		hits, more := SearchAll(context.Background(), roots, "Budget", limit)
		var out []string
		for _, h := range hits {
			out = append(out, h.Root+h.Path)
		}
		return strings.Join(out, "|"), more
	}
	if got, more := find(10); got != "bot:ben/budget.csv|shared/budget 2027.md|bot:ann/old budget.md" || more {
		t.Errorf("got %s, more %v", got, more)
	}
	if got, more := find(1); got != "bot:ben/budget.csv" || !more {
		t.Errorf("got %s, more %v", got, more)
	}
	// A folder that cannot be read is not the same as nothing found.
	roots = append(roots, NamedRoot{"bot:broken", Root{Dir: filepath.Join(m.SharedDir(), "budget 2027.md")}})
	if got, more := find(10); !strings.Contains(got, "bot:ben/budget.csv") || !more {
		t.Errorf("got %s, more %v", got, more)
	}
}
