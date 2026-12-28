package store

import (
	"context"
	"database/sql"

	"acorn/internal/domain"
)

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

type SideRecord struct {
	domain.SideChat
	ChatSeq int64
}

func scanSide(row scanner) (r SideRecord, err error) {
	err = row.Scan(&r.ID, &r.BotID, &r.ThreadID, &r.ChatSeq, asTime(&r.CreatedAt))
	return r, rowErr("side question", r.ID, err)
}

const sideCols = `id, bot_id, thread_id, chat_seq, created_at`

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

func (s *Store) Side(ctx context.Context, id string) (SideRecord, error) {
	return scanSide(s.db.QueryRowContext(ctx, `SELECT `+sideCols+` FROM side_chats WHERE id = ?`, id))
}

func (s *Store) SideByThread(ctx context.Context, threadID string) (SideRecord, error) {
	return scanSide(s.db.QueryRowContext(ctx, `SELECT `+sideCols+` FROM side_chats WHERE thread_id = ?`, threadID))
}

func (s *Store) SideOfBot(ctx context.Context, botID string) (SideRecord, error) {
	return scanSide(s.db.QueryRowContext(ctx, `SELECT `+sideCols+` FROM side_chats WHERE bot_id = ? ORDER BY created_at DESC, id DESC LIMIT 1`, botID))
}

func (s *Store) DeleteSide(ctx context.Context, id string) error {
	return s.tx(ctx, func(tx *sql.Tx) error { return purgeSide(ctx, tx, `id = ?`, id) })
}

func purgeSide(ctx context.Context, tx *sql.Tx, where, arg string) error {
	sides, err := list(ctx, tx, scanSide, `SELECT `+sideCols+` FROM side_chats WHERE `+where, arg)
	if err != nil {
		return err
	}
	for _, r := range sides {
		if err := purgeThread(ctx, tx, r.ThreadID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM side_chats WHERE id = ?`, r.ID); err != nil {
			return err
		}
	}
	return nil
}
