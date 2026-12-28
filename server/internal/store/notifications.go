package store

import (
	"context"
	"time"

	"acorn/internal/domain"
)

func (s *Store) CreateNotification(ctx context.Context, n domain.Notification) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO notifications (id, bot_id, title, body, item_id, created_at, read)
		VALUES (?, ?, ?, ?, ?, ?, ?)`, n.ID, n.BotID, n.Title, n.Body, n.ItemID, ms(n.CreatedAt), n.Read)
	return err
}

const liveNote = `deleted_at IS NULL AND NOT EXISTS (SELECT 1 FROM bots b WHERE b.id = notifications.bot_id AND b.deleted_at IS NOT NULL)`

const noteCols = `id, bot_id, title, body, item_id, created_at, read, snoozed_until, returned_at`

func scanNote(row scanner) (n domain.Notification, err error) {
	err = row.Scan(&n.ID, &n.BotID, &n.Title, &n.Body, &n.ItemID, asTime(&n.CreatedAt), &n.Read, asOptionalTime(&n.SnoozedUntil), asOptionalTime(&n.ReturnedAt))
	return n, rowErr("notification", n.ID, err)
}

func (s *Store) Notifications(ctx context.Context, limit int) ([]domain.Notification, error) {
	if limit <= 0 {
		limit = 200
	}
	return list(ctx, s.db, scanNote, `SELECT `+noteCols+` FROM notifications WHERE `+liveNote+`
		ORDER BY snoozed_until IS NULL, COALESCE(returned_at, created_at) DESC, id DESC LIMIT ?`, limit)
}

func (s *Store) Notification(ctx context.Context, id string) (domain.Notification, error) {
	return scanNote(s.db.QueryRowContext(ctx, `SELECT `+noteCols+` FROM notifications WHERE id = ? AND `+liveNote, id))
}

func (s *Store) SnoozeNotification(ctx context.Context, id string, until *time.Time) error {
	return checkAffected(s.db.ExecContext(ctx, `UPDATE notifications SET snoozed_until = ? WHERE id = ? AND `+liveNote, msPtr(until), id))
}

func (s *Store) WakeNotifications(ctx context.Context, now time.Time) ([]domain.Notification, error) {
	return list(ctx, s.db, scanNote, `UPDATE notifications SET snoozed_until = NULL, returned_at = ?1, read = 0
		WHERE snoozed_until <= ?1 AND `+liveNote+` RETURNING `+noteCols, ms(now))
}

func (s *Store) NextNotificationWake(ctx context.Context) (at *time.Time, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT MIN(snoozed_until) FROM notifications WHERE `+liveNote).Scan(asOptionalTime(&at))
	return at, err
}

func (s *Store) MarkNotificationsUnread(ctx context.Context, ids []string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE notifications SET read = 0 WHERE id`+inList, jsonList(ids))
	return err
}

func (s *Store) MarkNotificationsRead(ctx context.Context, ids []string, all bool) ([]string, error) {
	if all {
		return list(ctx, s.db, scanText, `UPDATE notifications SET read = 1 WHERE read = 0 AND snoozed_until IS NULL RETURNING id`)
	}
	return list(ctx, s.db, scanText, `UPDATE notifications SET read = 1 WHERE read = 0 AND id`+inList+` RETURNING id`, jsonList(ids))
}
