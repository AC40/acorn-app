package store

import (
	"context"
	"database/sql"

	"acorn/internal/domain"
)

// CreateUpload stores an upload record.
func (s *Store) CreateUpload(ctx context.Context, u domain.Upload) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO uploads (id, name, mime_type, size, path, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		u.ID, u.Name, u.MimeType, u.Size, u.Path, ms(u.CreatedAt))
	return err
}

// Upload returns one upload.
func (s *Store) Upload(ctx context.Context, id string) (u domain.Upload, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT id, name, mime_type, size, path, created_at FROM uploads WHERE id = ?`, id).
		Scan(&u.ID, &u.Name, &u.MimeType, &u.Size, &u.Path, asTime(&u.CreatedAt))
	u.URL = "/api/uploads/" + u.ID
	return u, notFound(err)
}

// UploadsOfThread lists the uploads the messages of the thread of a bot or a
// group carry, and those of its background tasks.
func (s *Store) UploadsOfThread(ctx context.Context, threadID string) ([]string, error) {
	return list(ctx, s.db, scanText, `SELECT u.id FROM uploads u WHERE EXISTS
		(SELECT 1 FROM items i WHERE (i.thread_id = ?1 OR i.thread_id IN (SELECT t.thread_id FROM tasks t
				WHERE t.owner_id = (SELECT id FROM bots WHERE thread_id = ?1) OR t.group_id = (SELECT id FROM groups WHERE thread_id = ?1))) AND i.kind IN ('user_message', 'assistant_message', 'bot_message', 'files', 'approval')
			AND i.data IS NOT NULL AND instr(i.data, u.id) > 0)`, threadID)
}

// DropUnusedUpload removes the row of an upload that no item and no kept
// version of a page names any more and returns its path ("" when it is still
// used).
func (s *Store) DropUnusedUpload(ctx context.Context, id string) (string, error) {
	var path string
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var used bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM items WHERE data IS NOT NULL AND instr(data, ?) > 0)
			OR EXISTS (SELECT 1 FROM pages WHERE instr(content, ?) > 0)
			OR EXISTS (SELECT 1 FROM page_versions WHERE instr(content, ?) > 0)`, id, id, id).Scan(&used); err != nil || used {
			return err
		}
		if err := tx.QueryRowContext(ctx, `SELECT path FROM uploads WHERE id = ?`, id).Scan(&path); err != nil {
			return notFound(err)
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM uploads WHERE id = ?`, id)
		return err
	})
	return path, err
}
