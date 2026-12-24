package store

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"acorn/internal/domain"
)

// --- providers ---

const providerCols = `id, name, kind, base_url, key_sealed, key_hint, enabled, created_at, updated_at`

func scanProvider(sc interface{ Scan(...any) error }) (domain.Provider, error) {
	var p domain.Provider
	var enabled int
	var created, updated int64
	if err := sc.Scan(&p.ID, &p.Name, &p.Kind, &p.BaseURL, &p.KeySealed, &p.KeyHint, &enabled, &created, &updated); err != nil {
		return p, notFound(err)
	}
	p.Enabled = enabled != 0
	p.CreatedAt, p.UpdatedAt = fromMs(created), fromMs(updated)
	return p, nil
}

// PutProvider creates or replaces a provider. apiKey nil keeps the stored key.
func (s *Store) PutProvider(ctx context.Context, p domain.Provider, apiKey *string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO providers (id, name, kind, base_url, enabled, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?) ON CONFLICT(id) DO UPDATE SET name = excluded.name, kind = excluded.kind,
			base_url = excluded.base_url, enabled = excluded.enabled, updated_at = excluded.updated_at`,
			p.ID, p.Name, p.Kind, p.BaseURL, boolInt(p.Enabled), ms(p.CreatedAt), ms(p.UpdatedAt)); err != nil {
			return err
		}
		if apiKey == nil {
			return nil
		}
		if *apiKey == "" {
			_, err := tx.ExecContext(ctx, `UPDATE providers SET key_sealed = NULL, key_hint = '' WHERE id = ?`, p.ID)
			return err
		}
		sealed, err := s.seal([]byte(*apiKey))
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE providers SET key_sealed = ?, key_hint = ? WHERE id = ?`, sealed, KeyHint(*apiKey), p.ID)
		return err
	})
}

// KeyHint shows the start and end of an API key, e.g. "sk-…a1b2".
func KeyHint(k string) string {
	if len(k) <= 8 {
		return "…"
	}
	prefix := k[:3]
	if i := strings.IndexAny(k, "-_"); i > 0 && i < 8 {
		prefix = k[:i+1]
	}
	return prefix + "…" + k[len(k)-4:]
}

// Provider returns one provider.
func (s *Store) Provider(ctx context.Context, id string) (domain.Provider, error) {
	return scanProvider(s.db.QueryRowContext(ctx, `SELECT `+providerCols+` FROM providers WHERE id = ?`, id))
}

// Providers lists stored providers.
func (s *Store) Providers(ctx context.Context) ([]domain.Provider, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+providerCols+` FROM providers ORDER BY created_at, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.Provider{}
	for rows.Next() {
		p, err := scanProvider(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// ProviderKey opens the API key of a provider ("" when none).
func (s *Store) ProviderKey(ctx context.Context, id string) (string, error) {
	p, err := s.Provider(ctx, id)
	if err != nil {
		return "", err
	}
	if len(p.KeySealed) == 0 {
		return "", nil
	}
	b, err := s.open(p.KeySealed)
	return string(b), err
}

// DeleteProvider removes a provider.
func (s *Store) DeleteProvider(ctx context.Context, id string) error {
	return checkAffected(s.db.ExecContext(ctx, `DELETE FROM providers WHERE id = ?`, id))
}

// --- notifications ---

// CreateNotification stores a notification.
func (s *Store) CreateNotification(ctx context.Context, n domain.Notification) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO notifications (id, bot_id, title, body, item_id, created_at, read)
		VALUES (?, ?, ?, ?, ?, ?, ?)`, n.ID, n.BotID, n.Title, n.Body, nullStr(n.ItemID), ms(n.CreatedAt), boolInt(n.Read))
	return err
}

// liveNote leaves out deleted notes and those of deleted bots (trash.go).
const liveNote = `deleted_at IS NULL AND NOT EXISTS (SELECT 1 FROM bots b WHERE b.id = notifications.bot_id AND b.deleted_at IS NOT NULL)`

const noteCols = `id, bot_id, title, body, item_id, created_at, read, snoozed_until, returned_at`

func scanNote(sc interface{ Scan(...any) error }) (domain.Notification, error) {
	var n domain.Notification
	var item sql.NullString
	var created int64
	var read int
	var snoozed, returned sql.NullInt64
	if err := sc.Scan(&n.ID, &n.BotID, &n.Title, &n.Body, &item, &created, &read, &snoozed, &returned); err != nil {
		return n, notFound(err)
	}
	n.ItemID = strFromNull(item)
	n.CreatedAt = fromMs(created)
	n.Read = read != 0
	n.SnoozedUntil, n.ReturnedAt = fromNullMs(snoozed), fromNullMs(returned)
	return n, nil
}

func (s *Store) notes(ctx context.Context, where, tail string, args ...any) ([]domain.Notification, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+noteCols+` FROM notifications WHERE `+where+` AND `+liveNote+` `+tail, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.Notification{}
	for rows.Next() {
		n, err := scanNote(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// Notifications lists the newest notifications first. One that came back
// from a snooze counts from then. Snoozed ones are in the list even when
// they are older than its end, so that none gets lost.
func (s *Store) Notifications(ctx context.Context, limit int) ([]domain.Notification, error) {
	if limit <= 0 {
		limit = 200
	}
	return s.notes(ctx, `1=1`, `ORDER BY snoozed_until IS NULL, COALESCE(returned_at, created_at) DESC, id DESC LIMIT ?`, limit)
}

// Notification returns one notification.
func (s *Store) Notification(ctx context.Context, id string) (domain.Notification, error) {
	return scanNote(s.db.QueryRowContext(ctx, `SELECT `+noteCols+` FROM notifications WHERE id = ? AND `+liveNote, id))
}

// SnoozeNotification hides a notification until a time (nil: shows it again now).
func (s *Store) SnoozeNotification(ctx context.Context, id string, until *time.Time) error {
	return checkAffected(s.db.ExecContext(ctx, `UPDATE notifications SET snoozed_until = ? WHERE id = ? AND `+liveNote, msPtr(until), id))
}

// WakeNotifications ends the snoozes that are over: those notifications are
// unread again and count as new from now. It returns them.
func (s *Store) WakeNotifications(ctx context.Context, now time.Time) ([]domain.Notification, error) {
	due, err := s.notes(ctx, `snoozed_until <= ?`, `ORDER BY snoozed_until`, ms(now))
	if err != nil {
		return nil, err
	}
	for i := range due {
		if _, err := s.db.ExecContext(ctx, `UPDATE notifications SET snoozed_until = NULL, returned_at = ?, read = 0 WHERE id = ?`, ms(now), due[i].ID); err != nil {
			return nil, err
		}
		due[i].SnoozedUntil, due[i].ReturnedAt, due[i].Read = nil, fromNullMs(sql.NullInt64{Int64: ms(now), Valid: true}), false
	}
	return due, nil
}

// NextNotificationWake is when the next snooze ends (nil: none is snoozed).
func (s *Store) NextNotificationWake(ctx context.Context) (*time.Time, error) {
	var at sql.NullInt64
	err := s.db.QueryRowContext(ctx, `SELECT MIN(snoozed_until) FROM notifications WHERE `+liveNote).Scan(&at)
	return fromNullMs(at), err
}

// MarkNotificationsUnread marks the given ids unread.
func (s *Store) MarkNotificationsUnread(ctx context.Context, ids []string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		for _, id := range ids {
			if _, err := tx.ExecContext(ctx, `UPDATE notifications SET read = 0 WHERE id = ?`, id); err != nil {
				return err
			}
		}
		return nil
	})
}

// MarkNotificationsRead marks the given ids read, or all when all is true.
func (s *Store) MarkNotificationsRead(ctx context.Context, ids []string, all bool) error {
	if all {
		_, err := s.db.ExecContext(ctx, `UPDATE notifications SET read = 1 WHERE read = 0 AND snoozed_until IS NULL`)
		return err
	}
	return s.tx(ctx, func(tx *sql.Tx) error {
		for _, id := range ids {
			if _, err := tx.ExecContext(ctx, `UPDATE notifications SET read = 1 WHERE id = ?`, id); err != nil {
				return err
			}
		}
		return nil
	})
}

// --- uploads ---

// CreateUpload stores an upload record.
func (s *Store) CreateUpload(ctx context.Context, u domain.Upload) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO uploads (id, name, mime_type, size, path, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		u.ID, u.Name, u.MimeType, u.Size, u.Path, ms(u.CreatedAt))
	return err
}

// Upload returns one upload.
func (s *Store) Upload(ctx context.Context, id string) (domain.Upload, error) {
	var u domain.Upload
	var created int64
	err := s.db.QueryRowContext(ctx, `SELECT id, name, mime_type, size, path, created_at FROM uploads WHERE id = ?`, id).
		Scan(&u.ID, &u.Name, &u.MimeType, &u.Size, &u.Path, &created)
	if err != nil {
		return u, notFound(err)
	}
	u.CreatedAt = fromMs(created)
	u.URL = "/api/uploads/" + u.ID
	return u, nil
}
