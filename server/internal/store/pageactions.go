package store

import (
	"context"
	"database/sql"
	"time"

	"acorn/internal/domain"
)

const actionRunsKept = 100

const collectionsMigration = `
CREATE TABLE collections (
	id         TEXT PRIMARY KEY,
	page_id    TEXT NOT NULL,
	name       TEXT NOT NULL,
	title      TEXT NOT NULL,
	columns    TEXT NOT NULL,
	rev        INTEGER NOT NULL,
	created_at INTEGER NOT NULL,
	updated_at INTEGER NOT NULL,
	deleted_at INTEGER,
	UNIQUE (page_id, name)
);
CREATE TABLE collection_rows (
	collection_id TEXT NOT NULL,
	id            TEXT NOT NULL,
	version       INTEGER NOT NULL,
	cells         TEXT NOT NULL,
	cell_versions TEXT NOT NULL,
	position      REAL NOT NULL,
	created_at    INTEGER NOT NULL,
	updated_at    INTEGER NOT NULL,
	updated_by    TEXT NOT NULL,
	deleted_rev   INTEGER,
	PRIMARY KEY (collection_id, id)
) WITHOUT ROWID;
CREATE INDEX collection_rows_position ON collection_rows(collection_id, position);
CREATE TABLE collection_changes (
	id            TEXT PRIMARY KEY,
	collection_id TEXT NOT NULL,
	rev           INTEGER NOT NULL,
	kind          TEXT NOT NULL,
	author        TEXT NOT NULL,
	via           TEXT NOT NULL,
	summary       TEXT NOT NULL,
	row_count     INTEGER NOT NULL,
	ops           TEXT NOT NULL,
	created_at    INTEGER NOT NULL,
	undo_of       TEXT,
	undone_by     TEXT
);
CREATE UNIQUE INDEX collection_changes_rev ON collection_changes(collection_id, rev);
CREATE TABLE page_action_runs (
	id          TEXT PRIMARY KEY,
	page_id     TEXT NOT NULL,
	key         TEXT NOT NULL,
	kind        TEXT NOT NULL,
	ref         TEXT NOT NULL,
	state       TEXT NOT NULL,
	detail      TEXT NOT NULL,
	started_at  INTEGER NOT NULL,
	finished_at INTEGER
);
CREATE INDEX page_action_runs_page ON page_action_runs(page_id, started_at);
CREATE TABLE page_action_confirms (
	page_id    TEXT NOT NULL,
	key        TEXT NOT NULL,
	created_at INTEGER NOT NULL,
	PRIMARY KEY (page_id, key)
);
`

func deletePageData(ctx context.Context, tx *sql.Tx, pageID string) error {
	for _, q := range []string{
		`DELETE FROM collection_rows WHERE collection_id IN (SELECT id FROM collections WHERE page_id = ?)`,
		`DELETE FROM collection_changes WHERE collection_id IN (SELECT id FROM collections WHERE page_id = ?)`,
		`DELETE FROM collections WHERE page_id = ?`,
		`DELETE FROM page_action_runs WHERE page_id = ?`,
		`DELETE FROM page_action_confirms WHERE page_id = ?`,
	} {
		if _, err := tx.ExecContext(ctx, q, pageID); err != nil {
			return err
		}
	}
	return nil
}

const actionRunCols = `id, page_id, key, kind, ref, state, detail, started_at, finished_at`

func scanActionRun(row scanner) (r domain.PageActionRun, err error) {
	err = row.Scan(&r.ID, &r.PageID, &r.Key, &r.Kind, &r.Ref, &r.State, &r.Detail, asTime(&r.StartedAt), asOptionalTime(&r.FinishedAt))
	return r, rowErr("page action", r.ID, err)
}

func (s *Store) StartActionRun(ctx context.Context, r domain.PageActionRun) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM page_action_runs WHERE page_id = ? AND key = ? AND state = 'running'`, r.PageID, r.Key).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return ErrConflict
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO page_action_runs (`+actionRunCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			r.ID, r.PageID, r.Key, r.Kind, r.Ref, r.State, r.Detail, ms(r.StartedAt), msPtr(r.FinishedAt)); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM page_action_runs WHERE page_id = ? AND state != 'running' AND id NOT IN
			(SELECT id FROM page_action_runs WHERE page_id = ? ORDER BY started_at DESC, id DESC LIMIT ?)`, r.PageID, r.PageID, actionRunsKept)
		return err
	})
}

func (s *Store) UpdateActionRun(ctx context.Context, r domain.PageActionRun) error {
	return checkAffected(s.db.ExecContext(ctx, `UPDATE page_action_runs SET ref = ?, state = ?, detail = ?, finished_at = ? WHERE id = ?`,
		r.Ref, r.State, r.Detail, msPtr(r.FinishedAt), r.ID))
}

func (s *Store) LatestActionRuns(ctx context.Context, pageID string) (map[string]domain.PageActionRun, error) {
	rs, err := list(ctx, s.db, scanActionRun, `SELECT `+actionRunCols+` FROM page_action_runs WHERE page_id = ? ORDER BY started_at, id`, pageID)
	out := map[string]domain.PageActionRun{}
	for _, r := range rs {
		out[r.Key] = r
	}
	return out, err
}

func (s *Store) RunningActionRuns(ctx context.Context) ([]domain.PageActionRun, error) {
	return list(ctx, s.db, scanActionRun, `SELECT `+actionRunCols+` FROM page_action_runs WHERE state = 'running' ORDER BY started_at, id`)
}

func (s *Store) ConfirmAction(ctx context.Context, pageID, key string, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO page_action_confirms (page_id, key, created_at) VALUES (?, ?, ?)`, pageID, key, ms(at))
	return err
}

func (s *Store) ConfirmedActions(ctx context.Context, pageID string) (map[string]bool, error) {
	return textSet(ctx, s.db, `SELECT key FROM page_action_confirms WHERE page_id = ?`, pageID)
}
