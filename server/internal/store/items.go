package store

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"time"

	"acorn/internal/domain"
)

const itemInsertCols = `id, thread_id, seq, turn_id, kind, author, status, text, data, created_at, updated_at`
const itemCols = itemInsertCols + `, reactions`

func scanItem(row scanner) (it domain.Item, err error) {
	err = row.Scan(&it.ID, &it.ThreadID, &it.Seq, &it.TurnID, &it.Kind, asJSON(&it.Author), &it.Status, &it.Text, (*[]byte)(&it.Data),
		asTime(&it.CreatedAt), asTime(&it.UpdatedAt), asJSON(&it.Reactions))
	return it, rowErr("item", it.ID, err)
}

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
		it.ID, it.ThreadID, it.Seq, it.TurnID, it.Kind, toJSON(it.Author), it.Status,
		it.Text, rawOrNull(it.Data), ms(it.CreatedAt), ms(it.UpdatedAt))
	return err
}

const itemByClientSQL = `SELECT id FROM items WHERE thread_id = ? AND kind = 'user_message' AND json_valid(data)
	AND json_extract(data, '$.clientId') = ? LIMIT 1`

func (s *Store) ItemByClient(ctx context.Context, threadID, clientID string) (domain.Item, error) {
	var id string
	if err := s.db.QueryRowContext(ctx, itemByClientSQL, threadID, clientID).Scan(&id); err != nil {
		return domain.Item{}, notFound(err)
	}
	return s.Item(ctx, id)
}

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

func (s *Store) SaveItem(ctx context.Context, it *domain.Item) error {
	var reactions []domain.Reaction
	err := s.db.QueryRowContext(ctx,
		`UPDATE items SET turn_id = ?, status = ?, text = ?, data = ?, updated_at = ? WHERE id = ? RETURNING reactions`,
		it.TurnID, it.Status, it.Text, rawOrNull(it.Data), ms(it.UpdatedAt), it.ID).Scan(asJSON(&reactions))
	if err != nil {
		return rowErr("item", it.ID, err)
	}
	it.Reactions = reactions
	return nil
}

func (s *Store) Item(ctx context.Context, id string) (domain.Item, error) {
	return scanItem(s.db.QueryRowContext(ctx, `SELECT `+itemCols+` FROM items WHERE id = ?`, id))
}

func (s *Store) ListItems(ctx context.Context, threadID string, before, after int64, limit int) ([]domain.Item, bool, error) {
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	q, args := `SELECT `+itemCols+` FROM items WHERE thread_id = ?`, []any{threadID}
	switch {
	case after > 0:
		q, args = q+` AND seq > ? ORDER BY seq LIMIT ?`, append(args, after)
	case before > 0:
		q, args = q+` AND seq < ? ORDER BY seq DESC LIMIT ?`, append(args, before)
	default:
		q += ` ORDER BY seq DESC LIMIT ?`
	}
	items, err := list(ctx, s.db, scanItem, q, append(args, limit+1)...)
	if err != nil {
		return nil, false, err
	}
	more := len(items) > limit
	items = items[:min(len(items), limit)]
	if after <= 0 {
		slices.Reverse(items)
	}
	return items, more, nil
}

func (s *Store) ItemsNaming(ctx context.Context, kinds []domain.ItemKind, word string, last int) ([]domain.Item, error) {
	return list(ctx, s.db, scanItem, `SELECT `+itemCols+` FROM items WHERE rowid > (SELECT coalesce(max(rowid), 0) FROM items) - ?
		AND kind`+inList+` AND (instr(coalesce(text, ''), ?) > 0 OR instr(coalesce(data, ''), ?) > 0) ORDER BY rowid DESC LIMIT 1000`,
		last, jsonList(kinds), word, word)
}

func (s *Store) ItemsByKind(ctx context.Context, threadID string, kinds []domain.ItemKind, beforeSeq int64, limit int) ([]domain.Item, error) {
	if beforeSeq <= 0 {
		beforeSeq = 1 << 62
	}
	is, arg := inList, jsonList(kinds)
	if len(kinds) == 1 {
		// SQLite then reads only this kind (items_thread_kind). With a list it
		// walks back over the whole thread, which is slow for a rare kind.
		is, arg = ` = ?`, string(kinds[0])
	}
	items, err := list(ctx, s.db, scanItem, `SELECT `+itemCols+` FROM items WHERE thread_id = ? AND seq < ? AND kind`+is+`
		ORDER BY seq DESC LIMIT ?`, threadID, beforeSeq, arg, limit)
	slices.Reverse(items)
	return items, err
}

func (s *Store) ItemsWithStatus(ctx context.Context, kind domain.ItemKind, status domain.ItemStatus) ([]domain.Item, error) {
	return list(ctx, s.db, scanItem, `SELECT `+itemCols+` FROM items WHERE kind = ? AND status = ?
		ORDER BY thread_id, seq`, kind, status)
}

func (s *Store) FinishStreamingItems(ctx context.Context, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE items SET status = 'cancelled', updated_at = ?
		WHERE status = 'streaming'`, ms(at))
	return err
}

func (s *Store) TurnItems(ctx context.Context, threadID, turnID string) ([]domain.Item, error) {
	return list(ctx, s.db, scanItem, `SELECT `+itemCols+` FROM items WHERE thread_id = ? AND turn_id = ? ORDER BY seq`, threadID, turnID)
}

func (s *Store) ItemBySeq(ctx context.Context, threadID string, seq int64) (domain.Item, error) {
	return scanItem(s.db.QueryRowContext(ctx, `SELECT `+itemCols+` FROM items WHERE thread_id = ? AND seq = ?`, threadID, seq))
}

func (s *Store) ItemsBetween(ctx context.Context, threadID string, from, to int64) ([]domain.Item, error) {
	return list(ctx, s.db, scanItem, `SELECT `+itemCols+` FROM items WHERE thread_id = ? AND seq BETWEEN ? AND ?
		ORDER BY seq LIMIT 200`, threadID, from, to)
}

func (s *Store) CountItems(ctx context.Context, threadID string, kinds []domain.ItemKind, after int64) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM items WHERE thread_id = ? AND seq > ? AND status NOT IN ('queued', 'cancelled') AND kind`+inList,
		threadID, after, jsonList(kinds)).Scan(&n)
	return n, err
}

func (s *Store) LastSeq(ctx context.Context, threadID string) (seq int64, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(seq), 0) FROM items WHERE thread_id = ?`, threadID).Scan(&seq)
	return seq, err
}

func (s *Store) LastSeqByBot(ctx context.Context, threadID, botID string, kinds []domain.ItemKind) (seq int64, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(seq), 0) FROM items WHERE thread_id = ? AND json_extract(author, '$.id') = ? AND kind`+inList,
		threadID, botID, jsonList(kinds)).Scan(&seq)
	return seq, err
}

func (s *Store) LatestPageCard(ctx context.Context, threadID, turnID, pageID string) (domain.Item, error) {
	return scanItem(s.db.QueryRowContext(ctx, `SELECT `+itemCols+` FROM items WHERE thread_id = ? AND turn_id = ? AND kind = 'page'
		AND json_extract(data, '$.pageId') = ? ORDER BY seq DESC LIMIT 1`, threadID, turnID, pageID))
}

type ChatWindow struct {
	Kinds        []domain.ItemKind
	OnlyProblems bool
	AfterSeq     int64
	Since        time.Time
	Limit        int
}

func (w ChatWindow) OldestFirst() bool { return w.AfterSeq > 0 || !w.Since.IsZero() }

const itemIsProblem = `(i.kind = 'error'
	OR (i.kind = 'tool_call' AND CASE WHEN json_valid(i.data) THEN json_extract(i.data, '$.status') END = 'failed')
	OR (i.kind = 'approval' AND CASE WHEN json_valid(i.data) THEN json_extract(i.data, '$.state') END IN ('denied', 'expired')))`

const itemIsFromUser = `(i.kind = 'user_message' AND json_extract(i.author, '$.type') = 'user')`

func (s *Store) ChatWindowItems(ctx context.Context, threadID string, w ChatWindow) (items []domain.Item, more bool, err error) {
	conds, args := []string{"i.thread_id = ?"}, []any{threadID}
	switch {
	case w.OnlyProblems:
		conds = append(conds, itemIsProblem)
	case len(w.Kinds) > 0:
		conds, args = append(conds, "i.kind"+inList), append(args, jsonList(w.Kinds))
	}
	if w.AfterSeq > 0 {
		conds, args = append(conds, "i.seq > ?"), append(args, w.AfterSeq)
	}
	if !w.Since.IsZero() {
		conds, args = append(conds, "i.created_at >= ?"), append(args, ms(w.Since))
	}
	order := "i.seq DESC"
	if w.OldestFirst() {
		order = "i.seq"
	}
	items, err = list(ctx, s.db, scanItem, `SELECT `+itemCols+` FROM items i WHERE `+strings.Join(conds, " AND ")+`
		ORDER BY `+order+` LIMIT ?`, append(args, w.Limit+1)...)
	if err != nil {
		return nil, false, err
	}
	more = len(items) > w.Limit
	items = items[:min(len(items), w.Limit)]
	if !w.OldestFirst() {
		slices.Reverse(items)
	}
	return items, more, nil
}

type ChatActivity struct {
	BotID        string
	UserMessages int
	Problems     int
	NewestSeq    int64
	LastUserAt   time.Time
}

func (s *Store) ChatActivitySince(ctx context.Context, since time.Time) ([]ChatActivity, error) {
	return list(ctx, s.db, func(row scanner) (a ChatActivity, err error) {
		err = row.Scan(&a.BotID, &a.UserMessages, &a.Problems, &a.NewestSeq, asTime(&a.LastUserAt))
		return a, rowErr("chat activity", a.BotID, err)
	}, `SELECT b.id, COALESCE(SUM(`+itemIsFromUser+`), 0), COALESCE(SUM(`+itemIsProblem+`), 0),
		(SELECT COALESCE(MAX(seq), 0) FROM items WHERE thread_id = b.thread_id),
		COALESCE(MAX(CASE WHEN `+itemIsFromUser+` THEN i.created_at END), 0)
		FROM bots b LEFT JOIN items i ON i.thread_id = b.thread_id AND i.created_at >= ?
		WHERE b.deleted_at IS NULL GROUP BY b.id ORDER BY 2 DESC, b.handle`, ms(since))
}

func (s *Store) ItemsAfter(ctx context.Context, threadID string, after int64, limit int) ([]domain.Item, error) {
	return list(ctx, s.db, scanItem, `SELECT `+itemCols+` FROM items WHERE thread_id = ? AND seq > ? ORDER BY seq LIMIT ?`, threadID, after, limit)
}
