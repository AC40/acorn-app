package storetest

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"acorn/internal/store"
)

func schema(t *testing.T, path string) (out []string) {
	t.Helper()
	st, err := store.Open(context.Background(), path, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	rows, err := st.DB().Query(`SELECT type || ' ' || name || ' ' || coalesce(sql, '') FROM sqlite_master UNION ALL SELECT 'version ' || version FROM schema_version ORDER BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	return out
}

// The copy is what the migrations make, and nothing is left beside it.
func TestFileIsANewDatabase(t *testing.T) {
	dir := t.TempDir()
	path := File(t, filepath.Join(dir, "copy.db"))
	if l, _ := os.ReadDir(dir); len(l) != 1 {
		t.Fatalf("%v", l)
	}
	got, want := schema(t, path), schema(t, filepath.Join(dir, "made.db"))
	if len(want) < 50 || !slices.Equal(got, want) {
		t.Fatalf("%d lines, want %d", len(got), len(want))
	}
}

func TestFileKeepsWhatIsThere(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.db")
	if err := os.WriteFile(path, []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(File(t, path)); string(b) != "mine" {
		t.Fatalf("%d bytes", len(b))
	}
}
