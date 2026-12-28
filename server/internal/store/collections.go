package store

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"acorn/internal/domain"
)

const CollectionChangesKept = 300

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

const collectionSelect = `SELECT c.id, c.page_id, p.bot_id, c.name, c.title, c.columns, c.rev, c.created_at, c.updated_at, c.deleted_at IS NOT NULL,
	(SELECT COUNT(*) FROM collection_rows r WHERE r.collection_id = c.id AND r.deleted_rev IS NULL)
	FROM collections c JOIN pages p ON p.id = c.page_id `

func scanCollection(row scanner) (c domain.Collection, err error) {
	c.Columns = []domain.Column{}
	err = row.Scan(&c.ID, &c.PageID, &c.BotID, &c.Name, &c.Title, asJSON(&c.Columns), &c.Rev, asTime(&c.CreatedAt), asTime(&c.UpdatedAt), &c.Deleted, &c.RowCount)
	return c, rowErr("collection", c.ID, err)
}

func (s *Store) Collections(ctx context.Context, pageID string) ([]domain.Collection, error) {
	return list(ctx, s.db, scanCollection, collectionSelect+`WHERE c.page_id = ? ORDER BY c.deleted_at IS NOT NULL, c.created_at, c.id`, pageID)
}

func (s *Store) Collection(ctx context.Context, pageID, idOrName string) (domain.Collection, error) {
	return collectionOf(ctx, s.db, pageID, idOrName)
}

func collectionOf(ctx context.Context, q queryer, pageID, idOrName string) (domain.Collection, error) {
	return scanCollection(q.QueryRowContext(ctx, collectionSelect+`WHERE c.page_id = ? AND (c.id = ? OR c.name = ?) ORDER BY c.id = ? DESC LIMIT 1`,
		pageID, idOrName, idOrName, idOrName))
}

const (
	collectionRowCols = `id, version, cells, cell_versions, position, created_at, updated_at, updated_by, deleted_rev`
	collectionRowRead = `SELECT id, version, cells, cell_versions, position, created_at, updated_at, updated_by, deleted_rev IS NOT NULL FROM collection_rows `
)

func scanCollectionRow(row scanner) (r domain.CollectionRow, err error) {
	r.Cells, r.CellVersions = map[string]any{}, map[string]int{}
	err = row.Scan(&r.ID, &r.Version, asJSON(&r.Cells), asJSON(&r.CellVersions), &r.Position, asTime(&r.CreatedAt), asTime(&r.UpdatedAt), asJSON(&r.UpdatedBy), &r.Deleted)
	return r, rowErr("collection row", r.ID, err)
}

func collectionRows(ctx context.Context, q queryer, collectionID string, limit int) ([]domain.CollectionRow, error) {
	if limit <= 0 {
		limit = -1
	}
	return list(ctx, q, scanCollectionRow, collectionRowRead+`WHERE collection_id = ? AND deleted_rev IS NULL ORDER BY position, id LIMIT ?`, collectionID, limit)
}

func (s *Store) CollectionRows(ctx context.Context, pageID, idOrName string) (domain.Collection, []domain.CollectionRow, error) {
	return s.FirstCollectionRows(ctx, pageID, idOrName, 0)
}

func (s *Store) FirstCollectionRows(ctx context.Context, pageID, idOrName string, limit int) (domain.Collection, []domain.CollectionRow, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return domain.Collection{}, nil, err
	}
	defer tx.Rollback()
	c, err := collectionOf(ctx, tx, pageID, idOrName)
	if err != nil {
		return c, nil, err
	}
	rows, err := collectionRows(ctx, tx, c.ID, limit)
	return c, rows, err
}

func (s *Store) CollectionRow(ctx context.Context, collectionID, id string) (domain.CollectionRow, error) {
	return scanCollectionRow(s.db.QueryRowContext(ctx, collectionRowRead+`WHERE collection_id = ? AND id = ?`, collectionID, id))
}

type CollectionTx struct {
	tx  *sql.Tx
	ctx context.Context
	C   domain.Collection
}

func (s *Store) ChangeCollection(ctx context.Context, pageID, idOrName string, fn func(t *CollectionTx) (*domain.CollectionChange, error)) (domain.Collection, *domain.CollectionChange, error) {
	var out domain.Collection
	var ch *domain.CollectionChange
	err := s.tx(ctx, func(tx *sql.Tx) error {
		c, err := collectionOf(ctx, tx, pageID, idOrName)
		if err != nil {
			return err
		}
		t := &CollectionTx{tx: tx, ctx: ctx, C: c}
		if ch, err = fn(t); err != nil {
			return err
		}
		if ch == nil {
			out = c
			return nil
		}
		out, err = finishChange(ctx, tx, t.C, ch)
		return err
	})
	return out, ch, err
}

func (s *Store) CreateCollection(ctx context.Context, c domain.Collection, rows []domain.CollectionRow, ch *domain.CollectionChange) (domain.Collection, error) {
	var out domain.Collection
	err := s.tx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE collections SET name = name || '-old-' || lower(substr(id, -6)) WHERE page_id = ? AND name = ? AND deleted_at IS NOT NULL`, c.PageID, c.Name)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO collections (id, page_id, name, title, columns, rev, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, 0, ?, ?)`, c.ID, c.PageID, c.Name, c.Title, toJSON(c.Columns), ms(c.CreatedAt), ms(c.CreatedAt))
		if err != nil {
			return conflict(err)
		}
		t := &CollectionTx{tx: tx, ctx: ctx, C: c}
		for _, r := range rows {
			if err := t.Insert(r); err != nil {
				return err
			}
		}
		out, err = finishChange(ctx, tx, c, ch)
		return err
	})
	return out, err
}

func finishChange(ctx context.Context, tx *sql.Tx, c domain.Collection, ch *domain.CollectionChange) (domain.Collection, error) {
	now := domain.Now()
	c.Rev++
	ch.ID, ch.CollectionID, ch.Rev, ch.CreatedAt = domain.NewID(), c.ID, c.Rev, now
	var deleted any
	if c.Deleted {
		deleted = ms(now)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE collections SET title = ?, columns = ?, rev = ?, updated_at = ?, deleted_at = ? WHERE id = ?`,
		c.Title, toJSON(c.Columns), c.Rev, ms(now), deleted, c.ID); err != nil {
		return c, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO collection_changes (id, collection_id, rev, kind, author, via, summary, row_count, ops, created_at, undo_of)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, ch.ID, c.ID, ch.Rev, ch.Kind, toJSON(ch.Author), ch.Via, ch.Summary, ch.Rows, toJSON(ch.Ops), ms(now), ch.UndoOf); err != nil {
		return c, err
	}
	if ch.UndoOf != nil {
		if err := markUndone(ctx, tx, *ch.UndoOf, ch.ID); err != nil {
			return c, err
		}
	}
	if err := pruneChanges(ctx, tx, c); err != nil {
		return c, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE pages SET updated_at = MAX(updated_at, ?), updated_by = 'data' WHERE id = ?`, ms(now), c.PageID); err != nil {
		return c, err
	}
	return collectionOf(ctx, tx, c.PageID, c.ID)
}

func markUndone(ctx context.Context, tx *sql.Tx, change, by string) error {
	if _, err := tx.ExecContext(ctx, `UPDATE collection_changes SET undone_by = ? WHERE id = ?`, by, change); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE collection_changes SET undone_by = NULL WHERE undone_by = ? AND id != ?`, change, change)
	return err
}

func pruneChanges(ctx context.Context, tx *sql.Tx, c domain.Collection) error {
	oldest := c.Rev - CollectionChangesKept
	if _, err := tx.ExecContext(ctx, `DELETE FROM collection_changes WHERE collection_id = ? AND rev <= ?`, c.ID, oldest); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM collection_rows WHERE collection_id = ? AND deleted_rev <= ?`, c.ID, oldest)
	return err
}

func (t *CollectionTx) Rows() ([]domain.CollectionRow, error) {
	return collectionRows(t.ctx, t.tx, t.C.ID, 0)
}

func (t *CollectionTx) Row(id string) (domain.CollectionRow, error) {
	return scanCollectionRow(t.tx.QueryRowContext(t.ctx, collectionRowRead+`WHERE collection_id = ? AND id = ?`, t.C.ID, id))
}

func (t *CollectionTx) Size() (int, error) {
	var n int
	err := t.tx.QueryRowContext(t.ctx, `SELECT COALESCE(SUM(LENGTH(cells)), 0) FROM collection_rows WHERE collection_id = ? AND deleted_rev IS NULL`, t.C.ID).Scan(&n)
	return n, err
}

func (t *CollectionTx) Insert(r domain.CollectionRow) error {
	_, err := t.tx.ExecContext(t.ctx, `INSERT INTO collection_rows (collection_id, `+collectionRowCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, NULL)`,
		t.C.ID, r.ID, r.Version, toJSON(r.Cells), toJSON(r.CellVersions), r.Position, ms(r.CreatedAt), ms(r.UpdatedAt), toJSON(r.UpdatedBy))
	return conflict(err)
}

func (t *CollectionTx) Save(r domain.CollectionRow) error {
	var deleted any
	if r.Deleted {
		deleted = t.C.Rev + 1
	}
	return checkAffected(t.tx.ExecContext(t.ctx, `UPDATE collection_rows SET version = ?, cells = ?, cell_versions = ?, position = ?, updated_at = ?, updated_by = ?, deleted_rev = ?
		WHERE collection_id = ? AND id = ?`, r.Version, toJSON(r.Cells), toJSON(r.CellVersions), r.Position, ms(r.UpdatedAt), toJSON(r.UpdatedBy), deleted, t.C.ID, r.ID))
}

func (t *CollectionTx) Change(id string) (domain.CollectionChange, error) {
	return scanChange(t.tx.QueryRowContext(t.ctx, `SELECT `+changeCols+` FROM collection_changes WHERE collection_id = ? AND id = ?`, t.C.ID, id))
}

func (t *CollectionTx) LastUserChange() (domain.CollectionChange, error) {
	return scanChange(t.tx.QueryRowContext(t.ctx, `SELECT `+changeCols+` FROM collection_changes WHERE collection_id = ? AND undone_by IS NULL
		AND undo_of IS NULL AND kind != 'create' AND json_extract(author, '$.type') = 'user' ORDER BY rev DESC LIMIT 1`, t.C.ID))
}

func (t *CollectionTx) CellAuthor(rowID, columnID string) (by domain.Author, err error) {
	err = t.tx.QueryRowContext(t.ctx, `SELECT author FROM collection_changes h WHERE collection_id = ? AND EXISTS (
		SELECT 1 FROM json_each(h.ops) op, json_each(op.value, '$.after') cell
		WHERE json_extract(op.value, '$.op') = ? AND json_extract(op.value, '$.row') = ? AND cell.key = ?)
		ORDER BY rev DESC LIMIT 1`, t.C.ID, domain.OpCells, rowID, columnID).Scan(asJSON(&by))
	return by, rowErr("author of cell", rowID+"/"+columnID, err)
}

const changeCols = `id, collection_id, rev, kind, author, via, summary, row_count, ops, created_at, undo_of, undone_by`

func scanChange(row scanner) (c domain.CollectionChange, err error) {
	err = row.Scan(&c.ID, &c.CollectionID, &c.Rev, &c.Kind, asJSON(&c.Author), &c.Via, &c.Summary, &c.Rows, asJSON(&c.Ops), asTime(&c.CreatedAt), &c.UndoOf, &c.UndoneBy)
	return c, rowErr("change", c.ID, err)
}

type ChangeFilter struct {
	BeforeRev, AfterRev int64
	AuthorType          string
	Limit               int
}

func (s *Store) CollectionChanges(ctx context.Context, collectionID string, f ChangeFilter) ([]domain.CollectionChange, error) {
	conds, args := []string{"collection_id = ?"}, []any{collectionID}
	if f.BeforeRev > 0 {
		conds, args = append(conds, "rev < ?"), append(args, f.BeforeRev)
	}
	if f.AfterRev > 0 {
		conds, args = append(conds, "rev > ?"), append(args, f.AfterRev)
	}
	if f.AuthorType != "" {
		conds, args = append(conds, "json_extract(author, '$.type') = ?"), append(args, f.AuthorType)
	}
	if f.Limit <= 0 || f.Limit > CollectionChangesKept {
		f.Limit = 50
	}
	return list(ctx, s.db, scanChange, `SELECT `+changeCols+` FROM collection_changes WHERE `+strings.Join(conds, " AND ")+` ORDER BY rev DESC LIMIT ?`, append(args, f.Limit)...)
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

func (s *Store) CollectionOfChange(ctx context.Context, pageID, changeID string) (string, error) {
	var id string
	err := s.db.QueryRowContext(ctx, `SELECT c.id FROM collection_changes h JOIN collections c ON c.id = h.collection_id
		WHERE h.id = ? AND c.page_id = ?`, changeID, pageID).Scan(&id)
	return id, notFound(err)
}
