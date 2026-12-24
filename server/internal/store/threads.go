package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"acorn/internal/domain"
)

const itemInsertCols = `id, thread_id, seq, turn_id, kind, author, status, text, data, created_at, updated_at`
const itemCols = itemInsertCols + `, reactions`

func scanItem(sc interface{ Scan(...any) error }) (domain.Item, error) {
	var it domain.Item
	var turn, text, data, reactions sql.NullString
	var author string
	var created, updated int64
	if err := sc.Scan(&it.ID, &it.ThreadID, &it.Seq, &turn, &it.Kind, &author, &it.Status, &text, &data, &created, &updated, &reactions); err != nil {
		return it, notFound(err)
	}
	it.Reactions = parseReactions(reactions)
	it.TurnID = strFromNull(turn)
	it.Text = strFromNull(text)
	if data.Valid && data.String != "" {
		it.Data = []byte(data.String)
	}
	_ = fromJSON(author, &it.Author)
	it.CreatedAt, it.UpdatedAt = fromMs(created), fromMs(updated)
	return it, nil
}

func scanItems(rows *sql.Rows) ([]domain.Item, error) {
	defer rows.Close()
	out := []domain.Item{}
	for rows.Next() {
		it, err := scanItem(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

func rawOrNull(b []byte) any {
	if len(b) == 0 {
		return nil
	}
	return string(b)
}

// CreateItem appends an item to its thread. It assigns it.Seq (and ID,
// CreatedAt, UpdatedAt when empty).
func (s *Store) CreateItem(ctx context.Context, it *domain.Item) error {
	itemDefaults(it)
	return s.tx(ctx, func(tx *sql.Tx) error { return insertItem(ctx, tx, it) })
}

func itemDefaults(it *domain.Item) {
	if it.ID == "" {
		it.ID = domain.NewID()
	}
	if it.CreatedAt.IsZero() {
		it.CreatedAt = domain.Now()
	}
	if it.UpdatedAt.IsZero() {
		it.UpdatedAt = it.CreatedAt
	}
}

func insertItem(ctx context.Context, tx *sql.Tx, it *domain.Item) error {
	if err := tx.QueryRowContext(ctx,
		`UPDATE threads SET last_seq = last_seq + 1 WHERE id = ? RETURNING last_seq`, it.ThreadID).Scan(&it.Seq); err != nil {
		return notFound(err)
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO items (`+itemInsertCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		it.ID, it.ThreadID, it.Seq, nullStr(it.TurnID), it.Kind, toJSON(it.Author), it.Status,
		nullStr(it.Text), rawOrNull(it.Data), ms(it.CreatedAt), ms(it.UpdatedAt))
	return err
}

// itemByClientSQL finds the user message an app sent under its own id
// (index items_client).
const itemByClientSQL = `SELECT id FROM items WHERE thread_id = ? AND kind = 'user_message' AND json_valid(data)
	AND json_extract(data, '$.clientId') = ? LIMIT 1`

// ItemByClient returns the user message of a thread with the sending app's
// id, or ErrNotFound.
func (s *Store) ItemByClient(ctx context.Context, threadID, clientID string) (domain.Item, error) {
	var id string
	if err := s.db.QueryRowContext(ctx, itemByClientSQL, threadID, clientID).Scan(&id); err != nil {
		return domain.Item{}, notFound(err)
	}
	return s.Item(ctx, id)
}

// CreateMessage stores a user message once: when the thread has a message
// with this clientID already, it becomes that message and repeat is true.
func (s *Store) CreateMessage(ctx context.Context, it *domain.Item, clientID string) (repeat bool, err error) {
	itemDefaults(it)
	var id string
	err = s.tx(ctx, func(tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx, itemByClientSQL, it.ThreadID, clientID).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return insertItem(ctx, tx, it)
		}
		return err
	})
	if err != nil || id == "" {
		return false, err
	}
	*it, err = s.Item(ctx, id)
	return true, err
}

// MoveItemToEnd gives an item the next seq of its thread when other items
// came after it, so that it shows at the end (a message that waited in the
// queue moves to where its turn starts). it.Seq is set; moved says whether
// it changed.
func (s *Store) MoveItemToEnd(ctx context.Context, it *domain.Item) (moved bool, err error) {
	err = s.tx(ctx, func(tx *sql.Tx) error {
		var seq, last int64
		if err := tx.QueryRowContext(ctx, `SELECT i.seq, t.last_seq FROM items i JOIN threads t ON t.id = i.thread_id WHERE i.id = ?`,
			it.ID).Scan(&seq, &last); err != nil {
			return notFound(err)
		}
		it.Seq = seq
		if seq >= last {
			return nil
		}
		if err := tx.QueryRowContext(ctx, `UPDATE threads SET last_seq = last_seq + 1 WHERE id = ? RETURNING last_seq`,
			it.ThreadID).Scan(&it.Seq); err != nil {
			return notFound(err)
		}
		_, err := tx.ExecContext(ctx, `UPDATE items SET seq = ? WHERE id = ?`, it.Seq, it.ID)
		moved = err == nil
		return err
	})
	return moved, err
}

// UpdateItem writes turn, status, text and data of an existing item.
func (s *Store) UpdateItem(ctx context.Context, it domain.Item) error {
	return s.SaveItem(ctx, &it)
}

// SaveItem is UpdateItem that also reads back the item's reactions (which
// only the reaction calls change), so a published snapshot is complete.
func (s *Store) SaveItem(ctx context.Context, it *domain.Item) error {
	var reactions sql.NullString
	err := s.db.QueryRowContext(ctx,
		`UPDATE items SET turn_id = ?, status = ?, text = ?, data = ?, updated_at = ? WHERE id = ? RETURNING reactions`,
		nullStr(it.TurnID), it.Status, nullStr(it.Text), rawOrNull(it.Data), ms(it.UpdatedAt), it.ID).Scan(&reactions)
	if err != nil {
		return notFound(err)
	}
	it.Reactions = parseReactions(reactions)
	return nil
}

func parseReactions(v sql.NullString) []domain.Reaction {
	if !v.Valid || v.String == "" {
		return nil
	}
	var rs []domain.Reaction
	if fromJSON(v.String, &rs) != nil || len(rs) == 0 {
		return nil
	}
	return rs
}

// Item returns one item.
func (s *Store) Item(ctx context.Context, id string) (domain.Item, error) {
	return scanItem(s.db.QueryRowContext(ctx, `SELECT `+itemCols+` FROM items WHERE id = ?`, id))
}

// ListItems pages a thread. With before > 0 it returns the newest items
// older than before; with after > 0 the oldest items newer than after;
// otherwise the newest items. Items are oldest first.
func (s *Store) ListItems(ctx context.Context, threadID string, before, after int64, limit int) ([]domain.Item, bool, error) {
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	var rows *sql.Rows
	var err error
	switch {
	case after > 0:
		rows, err = s.db.QueryContext(ctx, `SELECT `+itemCols+` FROM items WHERE thread_id = ? AND seq > ?
			ORDER BY seq ASC LIMIT ?`, threadID, after, limit+1)
	case before > 0:
		rows, err = s.db.QueryContext(ctx, `SELECT `+itemCols+` FROM items WHERE thread_id = ? AND seq < ?
			ORDER BY seq DESC LIMIT ?`, threadID, before, limit+1)
	default:
		rows, err = s.db.QueryContext(ctx, `SELECT `+itemCols+` FROM items WHERE thread_id = ?
			ORDER BY seq DESC LIMIT ?`, threadID, limit+1)
	}
	if err != nil {
		return nil, false, err
	}
	items, err := scanItems(rows)
	if err != nil {
		return nil, false, err
	}
	hasMore := len(items) > limit
	if hasMore {
		items = items[:limit]
	}
	if after <= 0 {
		for i, j := 0, len(items)-1; i < j; i, j = i+1, j-1 {
			items[i], items[j] = items[j], items[i]
		}
	}
	return items, hasMore, nil
}

// ItemsNaming returns items that hold a word, among the last ones of all
// threads, the newest first.
func (s *Store) ItemsNaming(ctx context.Context, kinds []string, word string, last int) ([]domain.Item, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+itemCols+` FROM items WHERE rowid > (SELECT coalesce(max(rowid), 0) FROM items) - ?
		AND kind IN (SELECT value FROM json_each(?)) AND (instr(coalesce(text, ''), ?) > 0 OR instr(coalesce(data, ''), ?) > 0) ORDER BY rowid DESC LIMIT 1000`,
		last, string(domain.MustJSON(kinds)), word, word)
	if err != nil {
		return nil, err
	}
	return scanItems(rows)
}

// ItemsByKind returns the newest items of the given kinds with seq < beforeSeq
// (0 = no bound), oldest first.
func (s *Store) ItemsByKind(ctx context.Context, threadID string, kinds []string, beforeSeq int64, limit int) ([]domain.Item, error) {
	if beforeSeq <= 0 {
		beforeSeq = 1 << 62
	}
	args := []any{threadID, beforeSeq}
	ph := make([]string, len(kinds))
	for i, k := range kinds {
		ph[i] = "?"
		args = append(args, k)
	}
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, `SELECT `+itemCols+` FROM items WHERE thread_id = ? AND seq < ?
		AND kind IN (`+strings.Join(ph, ",")+`) ORDER BY seq DESC LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	items, err := scanItems(rows)
	if err != nil {
		return nil, err
	}
	for i, j := 0, len(items)-1; i < j; i, j = i+1, j-1 {
		items[i], items[j] = items[j], items[i]
	}
	return items, nil
}

// ItemsWithStatus returns items of a kind in a status across all threads,
// oldest first (used to restore queues after a restart).
func (s *Store) ItemsWithStatus(ctx context.Context, kind, status string) ([]domain.Item, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+itemCols+` FROM items WHERE kind = ? AND status = ?
		ORDER BY thread_id, seq`, kind, status)
	if err != nil {
		return nil, err
	}
	return scanItems(rows)
}

// FinishStreamingItems marks items left streaming/queued by a crash.
func (s *Store) FinishStreamingItems(ctx context.Context, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE items SET status = 'cancelled', updated_at = ?
		WHERE status = 'streaming'`, ms(at))
	return err
}

// --- turns ---

// CreateTurn stores a running turn.
func (s *Store) CreateTurn(ctx context.Context, t domain.Turn) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO turns (id, thread_id, bot_id, trigger, status, brain, input_item_id, started_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, t.ID, t.ThreadID, t.BotID, t.Trigger, t.Status, toJSON(t.Brain),
		emptyNull(t.InputItemID), ms(t.StartedAt))
	return err
}

// FinishTurn records the end of a turn.
func (s *Store) FinishTurn(ctx context.Context, id, status, errText string, at time.Time) error {
	return checkAffected(s.db.ExecContext(ctx, `UPDATE turns SET status = ?, error = ?, finished_at = ? WHERE id = ?`,
		status, emptyNull(errText), ms(at), id))
}

// Turn returns one turn.
func (s *Store) Turn(ctx context.Context, id string) (domain.Turn, error) {
	var t domain.Turn
	var brain string
	var input, errText sql.NullString
	var started int64
	var finished sql.NullInt64
	err := s.db.QueryRowContext(ctx, `SELECT id, thread_id, bot_id, trigger, status, brain, input_item_id, started_at, finished_at, error
		FROM turns WHERE id = ?`, id).Scan(&t.ID, &t.ThreadID, &t.BotID, &t.Trigger, &t.Status, &brain, &input, &started, &finished, &errText)
	if err != nil {
		return t, notFound(err)
	}
	_ = fromJSON(brain, &t.Brain)
	t.InputItemID = input.String
	t.Error = errText.String
	t.StartedAt = fromMs(started)
	t.FinishedAt = fromNullMs(finished)
	return t, nil
}

// InterruptRunningTurns marks turns that were running when the server stopped.
func (s *Store) InterruptRunningTurns(ctx context.Context, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE turns SET status = 'cancelled', error = 'server restarted', finished_at = ?
		WHERE status = 'running'`, ms(at))
	return err
}

// --- runtime sessions ---

// RuntimeSession returns the stored session of a bot for a harness.
func (s *Store) RuntimeSession(ctx context.Context, botID, harness string) (domain.RuntimeSession, error) {
	var r domain.RuntimeSession
	var brain string
	var updated int64
	err := s.db.QueryRowContext(ctx, `SELECT bot_id, harness, brain, session_id, cost_usd, updated_at FROM runtime_sessions
		WHERE bot_id = ? AND harness = ?`, botID, harness).Scan(&r.BotID, &r.Harness, &brain, &r.SessionID, &r.CostUSD, &updated)
	if err != nil {
		return r, notFound(err)
	}
	_ = fromJSON(brain, &r.Brain)
	r.UpdatedAt = fromMs(updated)
	return r, nil
}

// PutRuntimeSession stores or replaces a session.
func (s *Store) PutRuntimeSession(ctx context.Context, r domain.RuntimeSession) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO runtime_sessions (bot_id, harness, brain, session_id, cost_usd, updated_at)
		VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT(bot_id, harness) DO UPDATE SET brain = excluded.brain,
		session_id = excluded.session_id, cost_usd = excluded.cost_usd, updated_at = excluded.updated_at`,
		r.BotID, r.Harness, toJSON(r.Brain), r.SessionID, r.CostUSD, ms(r.UpdatedAt))
	return err
}

// SetSessionCost records what a session has cost so far.
func (s *Store) SetSessionCost(ctx context.Context, botID, harness string, usd float64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE runtime_sessions SET cost_usd = ? WHERE bot_id = ? AND harness = ?`, usd, botID, harness)
	return err
}

// DeleteRuntimeSessions forgets all sessions of a bot, or one harness when
// harness is not empty.
func (s *Store) DeleteRuntimeSessions(ctx context.Context, botID, harness string) error {
	if harness == "" {
		_, err := s.db.ExecContext(ctx, `DELETE FROM runtime_sessions WHERE bot_id = ?`, botID)
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM runtime_sessions WHERE bot_id = ? AND harness = ?`, botID, harness)
	return err
}
