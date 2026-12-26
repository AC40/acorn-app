package store

import (
	"context"
	"fmt"
	"strings"
)

// Count is how many things of one kind there are.
type Count struct {
	Name string
	N    int
}

// Names are the names that the user gave to bots and groups, also those in the
// trash, and the handles of the bots. The diagnostics leave them out.
func (s *Store) Names(ctx context.Context) ([]string, error) {
	var out []string
	err := each(ctx, s.db, func(row scanner) error {
		var n string
		err := row.Scan(&n)
		out = append(out, n)
		return err
	}, `SELECT name FROM bots UNION SELECT handle FROM bots UNION SELECT name FROM groups`)
	return out, err
}

// Counts are for the diagnostics: numbers, no content.
func (s *Store) Counts(ctx context.Context) ([]Count, error) {
	from := []struct{ name, table string }{
		{"bots", "bots WHERE deleted_at IS NULL"}, {"groups", "groups"}, {"messages and steps", "items"}, {"turns", "turns"},
		{"routines", "routines"}, {"tasks", "tasks"}, {"open tasks", "tasks WHERE finished_at IS NULL"}, {"pages", "pages"},
		{"meetings", "meetings"}, {"memories", "memories"}, {"connections", "connections"}, {"secrets", "secrets"},
		{"mail accounts", "mail_accounts"}, {"devices", "devices"},
	}
	parts := make([]string, len(from))
	out := make([]Count, len(from))
	into := make([]any, len(from))
	for i, f := range from {
		parts[i] = "(SELECT COUNT(*) FROM " + f.table + ")"
		out[i].Name, into[i] = f.name, &out[i].N
	}
	if err := s.db.QueryRowContext(ctx, "SELECT "+strings.Join(parts, ", ")).Scan(into...); err != nil {
		return nil, fmt.Errorf("count: %w", err)
	}
	return out, nil
}
