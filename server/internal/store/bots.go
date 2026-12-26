package store

import (
	"context"
	"database/sql"
	"time"

	"acorn/internal/domain"
)

// unreadKinds are item kinds that count as unread when they arrive.
const unreadKinds = `('assistant_message','bot_message','approval','error','files',
	'sign_in','routine_notice','routine_suggestion')`

// notQuiet leaves out the answers of a routine run that had nothing to
// report, and notices that need nobody (data.quiet): they are in the
// thread, but they are not news.
const notQuiet = `(i.kind NOT IN ('assistant_message','routine_notice') OR NOT json_valid(i.data) OR json_extract(i.data, '$.quiet') IS NOT 1)`

const botCols = `b.id, b.handle, b.name, b.role, b.avatar, b.instructions, b.brain, b.permissions,
	b.approval_preset, b.connection_ids, b.secret_ids, b.thread_id, b.created_at, b.updated_at,
	b.last_activity_at, b.fallback,
	(SELECT COUNT(*) FROM items i WHERE i.thread_id = b.thread_id AND i.seq > b.last_read_seq AND i.kind IN ` + unreadKinds + ` AND ` + notQuiet + `),
	b.last_read_seq,
	(SELECT COALESCE(NULLIF(i.text, ''), 'Sent ' || json_extract(i.data, '$.files[0].name')) FROM items i WHERE i.thread_id = b.thread_id
		AND (i.kind IN ('user_message','assistant_message','bot_message') AND i.text IS NOT NULL AND i.text != ''
			OR i.kind = 'files' AND json_valid(i.data))
		AND ` + notQuiet + `
		ORDER BY i.seq DESC LIMIT 1), b.voice, b.limits`

func scanBot(row scanner) (b domain.Bot, err error) {
	b.ConnectionIDs = []string{}
	err = row.Scan(&b.ID, &b.Handle, &b.Name, &b.Role, asJSON(&b.Avatar), &b.Instructions, asJSON(&b.Brain), asJSON(&b.Permissions),
		&b.ApprovalPreset, asJSON(&b.ConnectionIDs), asJSON(&b.SecretIDs), &b.ThreadID, asTime(&b.CreatedAt), asTime(&b.UpdatedAt),
		asTime(&b.LastActivityAt), asJSON(&b.Fallback), &b.UnreadCount, &b.LastReadSeq, &b.LastItemPreview, asJSON(&b.Voice), asJSON(&b.Limits))
	if b.LastItemPreview != nil {
		// Enough for an app to find a line of prose after a table or a
		// heading; the apps cut it down to what fits their list.
		*b.LastItemPreview = domain.Truncate(*b.LastItemPreview, 480)
	}
	b.Avatar.Colors = domain.NonNil(b.Avatar.Colors)
	b.Status = domain.BotStatus{State: domain.StateIdle}
	return b, rowErr("bot", b.ID, err)
}

// CreateBot stores a bot and its thread.
func (s *Store) CreateBot(ctx context.Context, b domain.Bot) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO threads (id, bot_id, created_at) VALUES (?, ?, ?)`,
			b.ThreadID, b.ID, ms(b.CreatedAt)); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO bots (id, handle, name, role, avatar, instructions, brain,
			permissions, approval_preset, connection_ids, secret_ids, fallback, voice, limits, thread_id, created_at, updated_at, last_activity_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			b.ID, b.Handle, b.Name, b.Role, toJSON(b.Avatar), b.Instructions, toJSON(b.Brain),
			toJSON(b.Permissions), b.ApprovalPreset, toJSON(domain.NonNil(b.ConnectionIDs)), jsonOrNull(b.SecretIDs),
			fallbackJSON(b.Fallback), jsonOrNull(b.Voice), jsonOrNull(b.Limits), b.ThreadID, ms(b.CreatedAt), ms(b.UpdatedAt), ms(b.CreatedAt))
		return conflict(err)
	})
}

// UpdateBot changes the editable fields of a live bot. change gets the bot as it
// is stored at that moment, and no other change comes between; its error
// stores nothing.
func (s *Store) UpdateBot(ctx context.Context, id string, change func(b *domain.Bot) error) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		b, err := scanBot(tx.QueryRowContext(ctx, `SELECT `+botCols+` FROM bots b WHERE b.id = ? AND b.deleted_at IS NULL`, id))
		if err != nil {
			return err
		}
		if err := change(&b); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE bots SET handle = ?, name = ?, role = ?, avatar = ?, instructions = ?,
			brain = ?, permissions = ?, approval_preset = ?, connection_ids = ?, secret_ids = ?, fallback = ?, voice = ?, limits = ?, updated_at = ?
			WHERE id = ?`,
			b.Handle, b.Name, b.Role, toJSON(b.Avatar), b.Instructions, toJSON(b.Brain), toJSON(b.Permissions),
			b.ApprovalPreset, toJSON(domain.NonNil(b.ConnectionIDs)), jsonOrNull(b.SecretIDs), fallbackJSON(b.Fallback),
			jsonOrNull(b.Voice), jsonOrNull(b.Limits), ms(b.UpdatedAt), id)
		return conflict(err)
	})
}

// Bot returns a live bot by id or handle.
func (s *Store) Bot(ctx context.Context, idOrHandle string) (domain.Bot, error) {
	return scanBot(s.db.QueryRowContext(ctx, `SELECT `+botCols+` FROM bots b
		WHERE (b.id = ? OR b.handle = ?) AND b.deleted_at IS NULL`, idOrHandle, idOrHandle))
}

// BotByThread returns the bot that owns a thread.
func (s *Store) BotByThread(ctx context.Context, threadID string) (domain.Bot, error) {
	return scanBot(s.db.QueryRowContext(ctx, `SELECT `+botCols+` FROM bots b
		WHERE b.thread_id = ? AND b.deleted_at IS NULL`, threadID))
}

// Bots lists live bots, most recently active first.
func (s *Store) Bots(ctx context.Context) ([]domain.Bot, error) { return liveBots(ctx, s.db) }

func liveBots(ctx context.Context, q queryer) ([]domain.Bot, error) {
	return list(ctx, q, scanBot, `SELECT `+botCols+` FROM bots b WHERE b.deleted_at IS NULL
		ORDER BY b.last_activity_at DESC, b.id`)
}

// TouchBotActivity sets last_activity_at.
func (s *Store) TouchBotActivity(ctx context.Context, id string, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE bots SET last_activity_at = ? WHERE id = ?`, ms(at), id)
	return err
}

// MarkRead sets the read position of a bot's or a group's thread (never
// moves back).
func (s *Store) MarkRead(ctx context.Context, threadID string, seq int64) error {
	if _, err := s.db.ExecContext(ctx, `UPDATE bots SET last_read_seq = MAX(last_read_seq, ?) WHERE thread_id = ?`, seq, threadID); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `UPDATE groups SET last_read_seq = MAX(last_read_seq, ?) WHERE thread_id = ?`, seq, threadID)
	return err
}

// MarkUnread moves the read position of a bot's or a group's thread back to
// just before its newest message that counts as unread, so that the thread
// shows one unread message (more when more were unread already). It returns
// false when the thread has no such message.
func (s *Store) MarkUnread(ctx context.Context, threadID string) (bool, error) {
	var seq *int64
	if err := s.db.QueryRowContext(ctx, `SELECT MAX(i.seq) FROM items i WHERE i.thread_id = ? AND i.kind IN `+unreadKinds+` AND `+notQuiet,
		threadID).Scan(&seq); err != nil {
		return false, err
	}
	if seq == nil {
		return false, nil
	}
	for _, table := range []string{"bots", "groups"} {
		if _, err := s.db.ExecContext(ctx, `UPDATE `+table+` SET last_read_seq = MIN(last_read_seq, ?) WHERE thread_id = ?`, *seq-1, threadID); err != nil {
			return false, err
		}
	}
	return true, nil
}

// BotTokenGen returns the token generation of a bot (used to derive tokens).
func (s *Store) BotTokenGen(ctx context.Context, id string) (int64, error) {
	var g int64
	err := s.db.QueryRowContext(ctx, `SELECT token_gen FROM bots WHERE id = ? AND deleted_at IS NULL`, id).Scan(&g)
	return g, notFound(err)
}

func fallbackJSON(f *domain.Fallback) any {
	if f == nil || f.Mode == "" || f.Mode == domain.FallbackDefault {
		return nil
	}
	return toJSON(f)
}
