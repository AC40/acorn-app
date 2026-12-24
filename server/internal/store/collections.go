package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"time"

	"acorn/internal/domain"
)

// CollectionChangesKept is how many changes of a collection can be read and
// undone. A deleted row goes for good when its deletion is older than that.
const CollectionChangesKept = 300

// actionRunsKept is how many presses of a page's buttons are kept.
const actionRunsKept = 100

// collectionsMigration adds the data of pages: collections with their rows
// and history, and the runs of page buttons.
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

// deletePageData removes everything that belongs to a page's data (in the
// transaction that deletes the page).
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

const collectionSelect = `SELECT c.id, c.page_id, p.bot_id, c.name, c.title, c.columns, c.rev, c.created_at, c.updated_at, c.deleted_at,
	(SELECT COUNT(*) FROM collection_rows r WHERE r.collection_id = c.id AND r.deleted_rev IS NULL)
	FROM collections c JOIN pages p ON p.id = c.page_id `

func scanCollection(sc interface{ Scan(...any) error }) (domain.Collection, error) {
	var c domain.Collection
	var cols string
	var created, updated int64
	var deleted sql.NullInt64
	if err := sc.Scan(&c.ID, &c.PageID, &c.BotID, &c.Name, &c.Title, &cols, &c.Rev, &created, &updated, &deleted, &c.RowCount); err != nil {
		return c, notFound(err)
	}
	c.Columns = []domain.Column{}
	if err := fromJSON(cols, &c.Columns); err != nil {
		return c, err
	}
	c.CreatedAt, c.UpdatedAt, c.Deleted = fromMs(created), fromMs(updated), deleted.Valid
	return c, nil
}

func collections(ctx context.Context, q queryer, where string, args ...any) ([]domain.Collection, error) {
	rows, err := q.QueryContext(ctx, collectionSelect+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.Collection{}
	for rows.Next() {
		c, err := scanCollection(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// Collections lists the collections of a page in the order they were made,
// deleted ones (which can come back) last.
func (s *Store) Collections(ctx context.Context, pageID string) ([]domain.Collection, error) {
	return collections(ctx, s.db, `WHERE c.page_id = ? ORDER BY c.deleted_at IS NOT NULL, c.created_at, c.id`, pageID)
}

// Collection returns a page's collection by id or name. A collection of
// another page is not found.
func (s *Store) Collection(ctx context.Context, pageID, idOrName string) (domain.Collection, error) {
	return collectionOf(ctx, s.db, pageID, idOrName)
}

func collectionOf(ctx context.Context, q queryer, pageID, idOrName string) (domain.Collection, error) {
	return scanCollection(q.QueryRowContext(ctx, collectionSelect+`WHERE c.page_id = ? AND (c.id = ? OR c.name = ?) ORDER BY c.id = ? DESC LIMIT 1`,
		pageID, idOrName, idOrName, idOrName))
}

const collectionRowCols = `id, version, cells, cell_versions, position, created_at, updated_at, updated_by, deleted_rev`

func scanCollectionRow(sc interface{ Scan(...any) error }) (domain.CollectionRow, error) {
	var r domain.CollectionRow
	var cells, versions, by string
	var created, updated int64
	var deleted sql.NullInt64
	if err := sc.Scan(&r.ID, &r.Version, &cells, &versions, &r.Position, &created, &updated, &by, &deleted); err != nil {
		return r, notFound(err)
	}
	r.Cells, r.CellVersions = map[string]any{}, map[string]int{}
	for _, p := range []struct {
		s string
		v any
	}{{cells, &r.Cells}, {versions, &r.CellVersions}, {by, &r.UpdatedBy}} {
		if err := fromJSON(p.s, p.v); err != nil {
			return r, err
		}
	}
	r.CreatedAt, r.UpdatedAt, r.Deleted = fromMs(created), fromMs(updated), deleted.Valid
	return r, nil
}

// collectionRows reads the rows in order; limit 0 reads all.
func collectionRows(ctx context.Context, q queryer, collectionID string, limit int) ([]domain.CollectionRow, error) {
	if limit <= 0 {
		limit = -1 // SQLite: no limit
	}
	rows, err := q.QueryContext(ctx, `SELECT `+collectionRowCols+` FROM collection_rows WHERE collection_id = ? AND deleted_rev IS NULL ORDER BY position, id LIMIT ?`, collectionID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.CollectionRow{}
	for rows.Next() {
		r, err := scanCollectionRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// CollectionRows returns a collection and all its rows as they were at one
// moment (the rev belongs to the rows).
func (s *Store) CollectionRows(ctx context.Context, pageID, idOrName string) (domain.Collection, []domain.CollectionRow, error) {
	return s.FirstCollectionRows(ctx, pageID, idOrName, 0)
}

// FirstCollectionRows is CollectionRows for the first rows only; limit 0 is all.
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

// CollectionRow returns one row, also when it is deleted.
func (s *Store) CollectionRow(ctx context.Context, collectionID, id string) (domain.CollectionRow, error) {
	return scanCollectionRow(s.db.QueryRowContext(ctx, `SELECT `+collectionRowCols+` FROM collection_rows WHERE collection_id = ? AND id = ?`, collectionID, id))
}

// CollectionTx is one change of a collection in the making. Everything in
// it is stored, or nothing.
type CollectionTx struct {
	tx  *sql.Tx
	ctx context.Context
	// C is the collection as it is now; changes to Columns, Title and
	// Deleted are stored at the end.
	C domain.Collection
}

// ChangeCollection runs fn in a write transaction, one at a time. fn
// returns the change to record, or nil when nothing changed. The change gets
// its id, rev and time here.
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
		return finishChange(ctx, tx, &t.C, ch, &out)
	})
	return out, ch, err
}

// CreateCollection stores a new collection with its first rows as one change.
func (s *Store) CreateCollection(ctx context.Context, c domain.Collection, rows []domain.CollectionRow, ch *domain.CollectionChange) (domain.Collection, error) {
	var out domain.Collection
	err := s.tx(ctx, func(tx *sql.Tx) error {
		// A deleted collection gives its name away; undo can still bring it back.
		_, err := tx.ExecContext(ctx, `UPDATE collections SET name = name || '-old-' || lower(substr(id, -6)) WHERE page_id = ? AND name = ? AND deleted_at IS NOT NULL`, c.PageID, c.Name)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO collections (id, page_id, name, title, columns, rev, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, 0, ?, ?)`, c.ID, c.PageID, c.Name, c.Title, toJSON(c.Columns), ms(c.CreatedAt), ms(c.CreatedAt))
		if isUnique(err) {
			return ErrConflict
		}
		if err != nil {
			return err
		}
		t := &CollectionTx{tx: tx, ctx: ctx, C: c}
		for _, r := range rows {
			if err := t.Insert(r); err != nil {
				return err
			}
		}
		return finishChange(ctx, tx, &c, ch, &out)
	})
	return out, err
}

func finishChange(ctx context.Context, tx *sql.Tx, c *domain.Collection, ch *domain.CollectionChange, out *domain.Collection) error {
	now := domain.Now()
	c.Rev++
	ch.ID, ch.CollectionID, ch.Rev, ch.CreatedAt = domain.NewID(), c.ID, c.Rev, now
	var deleted any
	if c.Deleted {
		deleted = ms(now)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE collections SET title = ?, columns = ?, rev = ?, updated_at = ?, deleted_at = ? WHERE id = ?`,
		c.Title, toJSON(c.Columns), c.Rev, ms(now), deleted, c.ID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO collection_changes (id, collection_id, rev, kind, author, via, summary, row_count, ops, created_at, undo_of)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, ch.ID, c.ID, ch.Rev, ch.Kind, toJSON(ch.Author), ch.Via, ch.Summary, ch.Rows, toJSON(ch.Ops), ms(now), nullStr(ch.UndoOf)); err != nil {
		return err
	}
	if ch.UndoOf != nil {
		if _, err := tx.ExecContext(ctx, `UPDATE collection_changes SET undone_by = ? WHERE id = ?`, ch.ID, *ch.UndoOf); err != nil {
			return err
		}
		// Undoing an undo brings the first change back: it can be undone again.
		if _, err := tx.ExecContext(ctx, `UPDATE collection_changes SET undone_by = NULL WHERE undone_by = ? AND id != ?`, *ch.UndoOf, *ch.UndoOf); err != nil {
			return err
		}
	}
	oldest := c.Rev - CollectionChangesKept
	if _, err := tx.ExecContext(ctx, `DELETE FROM collection_changes WHERE collection_id = ? AND rev <= ?`, c.ID, oldest); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM collection_rows WHERE collection_id = ? AND deleted_rev <= ?`, c.ID, oldest); err != nil {
		return err
	}
	// The page counts as changed ("Updated 5 min ago"), but its text has no
	// new version.
	if _, err := tx.ExecContext(ctx, `UPDATE pages SET updated_at = MAX(updated_at, ?), updated_by = 'data' WHERE id = ?`, ms(now), c.PageID); err != nil {
		return err
	}
	var err error
	*out, err = collectionOf(ctx, tx, c.PageID, c.ID)
	return err
}

// Rows returns the rows that are not deleted, in order.
func (t *CollectionTx) Rows() ([]domain.CollectionRow, error) {
	return collectionRows(t.ctx, t.tx, t.C.ID, 0)
}

// Row returns one row, also when it is deleted.
func (t *CollectionTx) Row(id string) (domain.CollectionRow, error) {
	return scanCollectionRow(t.tx.QueryRowContext(t.ctx, `SELECT `+collectionRowCols+` FROM collection_rows WHERE collection_id = ? AND id = ?`, t.C.ID, id))
}

// Size is how many bytes the cells of the live rows take.
func (t *CollectionTx) Size() (int, error) {
	var n int
	err := t.tx.QueryRowContext(t.ctx, `SELECT COALESCE(SUM(LENGTH(cells)), 0) FROM collection_rows WHERE collection_id = ? AND deleted_rev IS NULL`, t.C.ID).Scan(&n)
	return n, err
}

// Insert adds a row; ErrConflict when its id is taken.
func (t *CollectionTx) Insert(r domain.CollectionRow) error {
	_, err := t.tx.ExecContext(t.ctx, `INSERT INTO collection_rows (collection_id, `+collectionRowCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, NULL)`,
		t.C.ID, r.ID, r.Version, toJSON(r.Cells), toJSON(r.CellVersions), r.Position, ms(r.CreatedAt), ms(r.UpdatedAt), toJSON(r.UpdatedBy))
	if isUnique(err) {
		return ErrConflict
	}
	return err
}

// Save stores a changed row (its Deleted flag too).
func (t *CollectionTx) Save(r domain.CollectionRow) error {
	var deleted any
	if r.Deleted {
		deleted = t.C.Rev + 1
	}
	return checkAffected(t.tx.ExecContext(t.ctx, `UPDATE collection_rows SET version = ?, cells = ?, cell_versions = ?, position = ?, updated_at = ?, updated_by = ?, deleted_rev = ?
		WHERE collection_id = ? AND id = ?`, r.Version, toJSON(r.Cells), toJSON(r.CellVersions), r.Position, ms(r.UpdatedAt), toJSON(r.UpdatedBy), deleted, t.C.ID, r.ID))
}

// Change returns one kept change with its ops.
func (t *CollectionTx) Change(id string) (domain.CollectionChange, error) {
	return scanChange(t.tx.QueryRowContext(t.ctx, `SELECT `+changeCols+` FROM collection_changes WHERE collection_id = ? AND id = ?`, t.C.ID, id))
}

// LastUserChange returns the newest change the user made that is neither
// undone nor an undo itself.
func (t *CollectionTx) LastUserChange() (domain.CollectionChange, error) {
	return scanChange(t.tx.QueryRowContext(t.ctx, `SELECT `+changeCols+` FROM collection_changes WHERE collection_id = ? AND undone_by IS NULL
		AND undo_of IS NULL AND kind != 'create' AND json_extract(author, '$.type') = 'user' ORDER BY rev DESC LIMIT 1`, t.C.ID))
}

const changeCols = `id, collection_id, rev, kind, author, via, summary, row_count, ops, created_at, undo_of, undone_by`

func scanChange(sc interface{ Scan(...any) error }) (domain.CollectionChange, error) {
	var c domain.CollectionChange
	var author, ops string
	var created int64
	var undoOf, undoneBy sql.NullString
	if err := sc.Scan(&c.ID, &c.CollectionID, &c.Rev, &c.Kind, &author, &c.Via, &c.Summary, &c.Rows, &ops, &created, &undoOf, &undoneBy); err != nil {
		return c, notFound(err)
	}
	_ = json.Unmarshal([]byte(author), &c.Author)
	if err := json.Unmarshal([]byte(ops), &c.Ops); err != nil {
		return c, err
	}
	c.CreatedAt, c.UndoOf, c.UndoneBy = fromMs(created), strFromNull(undoOf), strFromNull(undoneBy)
	return c, nil
}

// ChangeFilter narrows a history list.
type ChangeFilter struct {
	BeforeRev, AfterRev int64  // 0 = no bound
	AuthorType          string // "" = everyone
	Limit               int
}

// CollectionChanges lists the kept changes of a collection, newest first.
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
	rows, err := s.db.QueryContext(ctx, `SELECT `+changeCols+` FROM collection_changes WHERE `+strings.Join(conds, " AND ")+` ORDER BY rev DESC LIMIT ?`, append(args, f.Limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.CollectionChange{}
	for rows.Next() {
		c, err := scanChange(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// --- page buttons ---

const actionRunCols = `id, page_id, key, kind, ref, state, detail, started_at, finished_at`

func scanActionRuns(rows *sql.Rows, err error) ([]domain.PageActionRun, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.PageActionRun{}
	for rows.Next() {
		var r domain.PageActionRun
		var started int64
		var finished sql.NullInt64
		if err := rows.Scan(&r.ID, &r.PageID, &r.Key, &r.Kind, &r.Ref, &r.State, &r.Detail, &started, &finished); err != nil {
			return nil, err
		}
		r.StartedAt, r.FinishedAt = fromMs(started), fromNullMs(finished)
		out = append(out, r)
	}
	return out, rows.Err()
}

// StartActionRun stores a run; ErrConflict when the same button still runs.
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

// UpdateActionRun stores the state of a run.
func (s *Store) UpdateActionRun(ctx context.Context, r domain.PageActionRun) error {
	return checkAffected(s.db.ExecContext(ctx, `UPDATE page_action_runs SET ref = ?, state = ?, detail = ?, finished_at = ? WHERE id = ?`,
		r.Ref, r.State, r.Detail, msPtr(r.FinishedAt), r.ID))
}

// LatestActionRuns returns the newest run of each button of a page, by key.
func (s *Store) LatestActionRuns(ctx context.Context, pageID string) (map[string]domain.PageActionRun, error) {
	rs, err := scanActionRuns(s.db.QueryContext(ctx, `SELECT `+actionRunCols+` FROM page_action_runs WHERE page_id = ? ORDER BY started_at, id`, pageID))
	out := map[string]domain.PageActionRun{}
	for _, r := range rs {
		out[r.Key] = r
	}
	return out, err
}

// RunningActionRuns returns the runs that have not ended.
func (s *Store) RunningActionRuns(ctx context.Context) ([]domain.PageActionRun, error) {
	return scanActionRuns(s.db.QueryContext(ctx, `SELECT `+actionRunCols+` FROM page_action_runs WHERE state = 'running' ORDER BY started_at, id`))
}

// ConfirmAction remembers that the user agreed to what a button does.
func (s *Store) ConfirmAction(ctx context.Context, pageID, key string, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO page_action_confirms (page_id, key, created_at) VALUES (?, ?, ?)`, pageID, key, ms(at))
	return err
}

// ConfirmedActions returns the keys the user agreed to on a page.
func (s *Store) ConfirmedActions(ctx context.Context, pageID string) (map[string]bool, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT key FROM page_action_confirms WHERE page_id = ?`, pageID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, err
		}
		out[k] = true
	}
	return out, rows.Err()
}

// CollectionOfChange returns the id of the collection a change belongs to,
// when that collection is on the page.
func (s *Store) CollectionOfChange(ctx context.Context, pageID, changeID string) (string, error) {
	var id string
	err := s.db.QueryRowContext(ctx, `SELECT c.id FROM collection_changes h JOIN collections c ON c.id = h.collection_id
		WHERE h.id = ? AND c.page_id = ?`, changeID, pageID).Scan(&id)
	return id, notFound(err)
}
