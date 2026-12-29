package store

import (
	"context"
	"database/sql"

	"acorn/internal/domain"
)

type Tracker struct {
	ID, PageID, BotID, Name, Title string
	Table                          [][]string
}

type trackerColumn struct {
	ID, Name string
	Deleted  bool
	Options  []struct{ ID, Name string }
}

func (c trackerColumn) text(v any) string {
	switch v := v.(type) {
	case nil:
		return ""
	case bool:
		return map[bool]string{true: "yes", false: "no"}[v]
	case string:
		for _, o := range c.Options {
			if o.ID == v {
				return o.Name
			}
		}
		return v
	}
	return string(domain.MustJSON(v))
}

func (s *Store) Trackers(ctx context.Context) ([]Tracker, error) {
	type stored struct {
		Tracker
		columns []trackerColumn
	}
	found, err := list(ctx, s.db, func(row scanner) (t stored, err error) {
		err = row.Scan(&t.ID, &t.PageID, &t.BotID, &t.Name, &t.Title, asJSON(&t.columns))
		return t, rowErr("tracker", t.ID, err)
	}, `SELECT c.id, c.page_id, p.bot_id, c.name, c.title, c.columns FROM collections c JOIN pages p ON p.id = c.page_id
		JOIN bots b ON b.id = p.bot_id WHERE c.deleted_at IS NULL AND b.deleted_at IS NULL ORDER BY c.created_at, c.id`)
	if err != nil {
		return nil, err
	}
	var out []Tracker
	for _, t := range found {
		rows, err := list(ctx, s.db, func(row scanner) (cells map[string]any, err error) {
			err = row.Scan(asJSON(&cells))
			return cells, rowErr("tracker", t.ID, err)
		}, `SELECT cells FROM collection_rows WHERE collection_id = ? AND deleted_rev IS NULL ORDER BY position, id`, t.ID)
		if err != nil {
			return nil, err
		}
		t.Table = make([][]string, len(rows)+1)
		for _, c := range t.columns {
			if c.Deleted {
				continue
			}
			t.Table[0] = append(t.Table[0], c.Name)
			for i, cells := range rows {
				t.Table[i+1] = append(t.Table[i+1], c.text(cells[c.ID]))
			}
		}
		out = append(out, t.Tracker)
	}
	return out, nil
}

func (s *Store) DeleteTracker(ctx context.Context, id string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		for _, q := range []string{
			`DELETE FROM collection_rows WHERE collection_id = ?`,
			`DELETE FROM collection_changes WHERE collection_id = ?`,
			`DELETE FROM collections WHERE id = ?`,
		} {
			if _, err := tx.ExecContext(ctx, q, id); err != nil {
				return err
			}
		}
		return nil
	})
}
