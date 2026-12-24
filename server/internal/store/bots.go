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
const notQuiet = `(i.kind NOT IN ('assistant_message','routine_notice') OR COALESCE(i.data, '') NOT LIKE '%"quiet":true%')`

const botCols = `b.id, b.handle, b.name, b.role, b.avatar, b.instructions, b.brain, b.permissions,
	b.approval_preset, b.connection_ids, b.secret_ids, b.thread_id, b.created_at, b.updated_at,
	b.last_activity_at, b.fallback,
	(SELECT COUNT(*) FROM items i WHERE i.thread_id = b.thread_id AND i.seq > b.last_read_seq AND i.kind IN ` + unreadKinds + ` AND ` + notQuiet + `),
	b.last_read_seq,
	(SELECT COALESCE(NULLIF(i.text, ''), 'Sent ' || json_extract(i.data, '$.files[0].name')) FROM items i WHERE i.thread_id = b.thread_id
		AND (i.kind IN ('user_message','assistant_message','bot_message') AND i.text IS NOT NULL AND i.text != ''
			OR i.kind = 'files' AND json_valid(i.data))
		AND ` + notQuiet + `
		ORDER BY i.seq DESC LIMIT 1), b.voice`

func scanBot(sc interface{ Scan(...any) error }) (domain.Bot, error) {
	var b domain.Bot
	var avatar, brain, perms, conns string
	var secrets, preview, fallback, voice sql.NullString
	var created, updated, activity int64
	err := sc.Scan(&b.ID, &b.Handle, &b.Name, &b.Role, &avatar, &b.Instructions, &brain, &perms,
		&b.ApprovalPreset, &conns, &secrets, &b.ThreadID, &created, &updated, &activity, &fallback,
		&b.UnreadCount, &b.LastReadSeq, &preview, &voice)
	if err != nil {
		return b, notFound(err)
	}
	_ = fromJSON(avatar, &b.Avatar)
	_ = fromJSON(brain, &b.Brain)
	_ = fromJSON(perms, &b.Permissions)
	b.ConnectionIDs = []string{}
	_ = fromJSON(conns, &b.ConnectionIDs)
	b.SecretIDs = idsFromNull(secrets)
	b.Fallback = fallbackFrom(fallback)
	if voice.Valid {
		_ = fromJSON(voice.String, &b.Voice)
	}
	b.CreatedAt, b.UpdatedAt, b.LastActivityAt = fromMs(created), fromMs(updated), fromMs(activity)
	if preview.Valid {
		// Enough for an app to find a line of prose after a table or a
		// heading; the apps cut it down to what fits their list.
		p := domain.Truncate(preview.String, 480)
		b.LastItemPreview = &p
	}
	b.Avatar.Colors = domain.NonNil(b.Avatar.Colors)
	b.Status = domain.BotStatus{State: domain.StateIdle}
	return b, nil
}

// CreateBot stores a bot and its thread.
func (s *Store) CreateBot(ctx context.Context, b domain.Bot) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO threads (id, bot_id, created_at) VALUES (?, ?, ?)`,
			b.ThreadID, b.ID, ms(b.CreatedAt)); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO bots (id, handle, name, role, avatar, instructions, brain,
			permissions, approval_preset, connection_ids, secret_ids, thread_id, created_at, updated_at, last_activity_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			b.ID, b.Handle, b.Name, b.Role, toJSON(b.Avatar), b.Instructions, toJSON(b.Brain),
			toJSON(b.Permissions), b.ApprovalPreset, toJSON(domain.NonNil(b.ConnectionIDs)), nullableIDs(b.SecretIDs),
			b.ThreadID, ms(b.CreatedAt), ms(b.UpdatedAt), ms(b.CreatedAt))
		if f := fallbackJSON(b.Fallback); err == nil && f != nil {
			_, err = tx.ExecContext(ctx, `UPDATE bots SET fallback = ? WHERE id = ?`, f, b.ID)
		}
		if isUnique(err) {
			return ErrConflict
		}
		if err == nil && b.Voice != nil {
			err = setBotVoice(ctx, tx, b)
		}
		return err
	})
}

// setBotVoice stores the voice of a bot (nil = the one from Settings).
func setBotVoice(ctx context.Context, db interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}, b domain.Bot) error {
	var v any
	if b.Voice != nil {
		v = toJSON(b.Voice)
	}
	_, err := db.ExecContext(ctx, `UPDATE bots SET voice = ? WHERE id = ?`, v, b.ID)
	return err
}

// UpdateBot writes all editable fields of b.
func (s *Store) UpdateBot(ctx context.Context, b domain.Bot) error {
	_, err := s.db.ExecContext(ctx, `UPDATE bots SET handle = ?, name = ?, role = ?, avatar = ?, instructions = ?,
		brain = ?, permissions = ?, approval_preset = ?, connection_ids = ?, secret_ids = ?, fallback = ?, updated_at = ?
		WHERE id = ? AND deleted_at IS NULL`,
		b.Handle, b.Name, b.Role, toJSON(b.Avatar), b.Instructions, toJSON(b.Brain), toJSON(b.Permissions),
		b.ApprovalPreset, toJSON(domain.NonNil(b.ConnectionIDs)), nullableIDs(b.SecretIDs), fallbackJSON(b.Fallback), ms(b.UpdatedAt), b.ID)
	if isUnique(err) {
		return ErrConflict
	}
	if err != nil {
		return err
	}
	return setBotVoice(ctx, s.db, b)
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
func (s *Store) Bots(ctx context.Context) ([]domain.Bot, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+botCols+` FROM bots b WHERE b.deleted_at IS NULL
		ORDER BY b.last_activity_at DESC, b.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.Bot{}
	for rows.Next() {
		b, err := scanBot(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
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
	var seq sql.NullInt64
	if err := s.db.QueryRowContext(ctx, `SELECT MAX(i.seq) FROM items i WHERE i.thread_id = ? AND i.kind IN `+unreadKinds+` AND `+notQuiet,
		threadID).Scan(&seq); err != nil {
		return false, err
	}
	if !seq.Valid {
		return false, nil
	}
	for _, table := range []string{"bots", "groups"} {
		if _, err := s.db.ExecContext(ctx, `UPDATE `+table+` SET last_read_seq = MIN(last_read_seq, ?) WHERE thread_id = ?`, seq.Int64-1, threadID); err != nil {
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

// RotateBotToken increments the token generation, invalidating old tokens.
func (s *Store) RotateBotToken(ctx context.Context, id string) error {
	return checkAffected(s.db.ExecContext(ctx, `UPDATE bots SET token_gen = token_gen + 1 WHERE id = ?`, id))
}
