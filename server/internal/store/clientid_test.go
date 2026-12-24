package store

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

func TestItemByClientUsesItsIndex(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, filepath.Join(t.TempDir(), "a.db"), NewDevSealer())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	rows, err := s.db.QueryContext(ctx, "EXPLAIN QUERY PLAN "+itemByClientSQL, "t", "c")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var plan string
	for rows.Next() {
		var id, parent, x int
		var d string
		if err := rows.Scan(&id, &parent, &x, &d); err != nil {
			t.Fatal(err)
		}
		plan += d + "\n"
	}
	if !strings.Contains(plan, "items_client") {
		t.Fatalf("plan: %s", plan)
	}
}
