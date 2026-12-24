package store

import (
	"context"
	"database/sql"

	"acorn/internal/domain"
)

// turnsMigration adds the fallback brain of a bot (NULL = the server's
// default) and side questions. The thread of a side question has side_id
// set and bot_id ”, like the thread of a task.
const turnsMigration = `
ALTER TABLE bots ADD COLUMN fallback TEXT;
CREATE TABLE side_chats (
	id         TEXT PRIMARY KEY,
	bot_id     TEXT NOT NULL,
	thread_id  TEXT NOT NULL UNIQUE,
	chat_seq   INTEGER NOT NULL,
	created_at INTEGER NOT NULL
);
CREATE INDEX side_chats_bot ON side_chats(bot_id, created_at);
ALTER TABLE threads ADD COLUMN side_id TEXT;
`

func fallbackJSON(f *domain.Fallback) any {
	if f == nil || f.Mode == "" || f.Mode == domain.FallbackDefault {
		return nil
	}
	return toJSON(f)
}

func fallbackFrom(s sql.NullString) *domain.Fallback {
	if !s.Valid || s.String == "" {
		return nil
	}
	var f domain.Fallback
	if fromJSON(s.String, &f) != nil || f.Mode == "" {
		return nil
	}
	return &f
}

// RunningTurns returns the turns that have not ended, oldest first. At the
// start of the server these are the ones its stop cut off.
func (s *Store) RunningTurns(ctx context.Context) ([]domain.Turn, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM turns WHERE status = 'running' ORDER BY started_at, id`)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	out := make([]domain.Turn, 0, len(ids))
	for _, id := range ids {
		t, err := s.Turn(ctx, id)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// SetTurnBrain records that another brain went on with a turn.
func (s *Store) SetTurnBrain(ctx context.Context, id string, b domain.Brain) error {
	_, err := s.db.ExecContext(ctx, `UPDATE turns SET brain = ? WHERE id = ?`, toJSON(b), id)
	return err
}

// TakeSetting deletes a setting and says whether it was there. Of several
// callers only one gets true.
func (s *Store) TakeSetting(ctx context.Context, key string) (bool, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM settings WHERE key = ?`, key)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// CountItems counts the items of the given kinds in a thread after a seq,
// without the ones that wait or were taken back.
func (s *Store) CountItems(ctx context.Context, threadID string, kinds []string, after int64) (int, error) {
	q, args := `SELECT COUNT(*) FROM items WHERE thread_id = ? AND seq > ? AND status NOT IN ('queued', 'cancelled') AND kind IN (`, []any{threadID, after}
	for i, k := range kinds {
		if i > 0 {
			q += ","
		}
		q += "?"
		args = append(args, k)
	}
	var n int
	err := s.db.QueryRowContext(ctx, q+")", args...).Scan(&n)
	return n, err
}

// LastSeq is the seq of the newest item of a thread, 0 when it is empty.
func (s *Store) LastSeq(ctx context.Context, threadID string) (int64, error) {
	var n sql.NullInt64
	err := s.db.QueryRowContext(ctx, `SELECT MAX(seq) FROM items WHERE thread_id = ?`, threadID).Scan(&n)
	return n.Int64, err
}

// --- side questions ---

// SideRecord is a stored side question. ChatSeq is the newest item of the
// bot's chat when it was opened.
type SideRecord struct {
	domain.SideChat
	ChatSeq int64
}

func scanSide(sc interface{ Scan(...any) error }) (SideRecord, error) {
	var r SideRecord
	var at int64
	if err := sc.Scan(&r.ID, &r.BotID, &r.ThreadID, &r.ChatSeq, &at); err != nil {
		return r, notFound(err)
	}
	r.CreatedAt = fromMs(at)
	return r, nil
}

const sideCols = `id, bot_id, thread_id, chat_seq, created_at`

// CreateSide stores a side question and its thread.
func (s *Store) CreateSide(ctx context.Context, r SideRecord) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO threads (id, bot_id, side_id, created_at) VALUES (?, '', ?, ?)`,
			r.ThreadID, r.ID, ms(r.CreatedAt)); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO side_chats (`+sideCols+`) VALUES (?, ?, ?, ?, ?)`,
			r.ID, r.BotID, r.ThreadID, r.ChatSeq, ms(r.CreatedAt))
		return err
	})
}

// Side returns a side question by id.
func (s *Store) Side(ctx context.Context, id string) (SideRecord, error) {
	return scanSide(s.db.QueryRowContext(ctx, `SELECT `+sideCols+` FROM side_chats WHERE id = ?`, id))
}

// SideByThread returns the side question that owns a thread.
func (s *Store) SideByThread(ctx context.Context, threadID string) (SideRecord, error) {
	return scanSide(s.db.QueryRowContext(ctx, `SELECT `+sideCols+` FROM side_chats WHERE thread_id = ?`, threadID))
}

// SideOfBot returns the newest side question of a bot.
func (s *Store) SideOfBot(ctx context.Context, botID string) (SideRecord, error) {
	return scanSide(s.db.QueryRowContext(ctx, `SELECT `+sideCols+` FROM side_chats WHERE bot_id = ? ORDER BY created_at DESC, id DESC LIMIT 1`, botID))
}

// DeleteSide removes a side question with its thread.
func (s *Store) DeleteSide(ctx context.Context, id string) error {
	return s.tx(ctx, func(tx *sql.Tx) error { return purgeSide(ctx, tx, `id = ?`, id) })
}

// purgeSide removes the side questions that match where.
func purgeSide(ctx context.Context, tx *sql.Tx, where, arg string) error {
	rows, err := tx.QueryContext(ctx, `SELECT id, thread_id FROM side_chats WHERE `+where, arg)
	if err != nil {
		return err
	}
	var all [][2]string
	for rows.Next() {
		var x [2]string
		if err := rows.Scan(&x[0], &x[1]); err != nil {
			rows.Close()
			return err
		}
		all = append(all, x)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for _, x := range all {
		if err := purgeThread(ctx, tx, x[1]); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM side_chats WHERE id = ?`, x[0]); err != nil {
			return err
		}
	}
	return nil
}

// ChatSessions returns the agent sessions of a bot's own chat, one per
// agent (not those of its groups and tasks).
func (s *Store) ChatSessions(ctx context.Context, botID string) ([]domain.RuntimeSession, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT bot_id, harness, brain, session_id, cost_usd, updated_at FROM runtime_sessions
		WHERE bot_id = ? AND instr(harness, '@') = 0 AND instr(harness, '#') = 0`, botID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.RuntimeSession
	for rows.Next() {
		var r domain.RuntimeSession
		var brain string
		var at int64
		if err := rows.Scan(&r.BotID, &r.Harness, &brain, &r.SessionID, &r.CostUSD, &at); err != nil {
			return nil, err
		}
		_ = fromJSON(brain, &r.Brain)
		r.UpdatedAt = fromMs(at)
		out = append(out, r)
	}
	return out, rows.Err()
}
