package store

import (
	"context"
	"database/sql"

	"acorn/internal/domain"
)

const memoryFileCols = `f.id, f.bot_id, f.path, f.content, f.created_at, f.updated_at`

func scanMemoryFile(row scanner) (f domain.MemoryFile, err error) {
	err = row.Scan(&f.ID, &f.BotID, &f.Path, &f.Content, asTime(&f.CreatedAt), asTime(&f.UpdatedAt))
	return f, rowErr("memory file", f.ID, err)
}

func (s *Store) MemoryFile(ctx context.Context, id string) (domain.MemoryFile, error) {
	return scanMemoryFile(s.db.QueryRowContext(ctx, `SELECT `+memoryFileCols+` FROM memory_files f WHERE f.id = ?`, id))
}

func (s *Store) MemoryFiles(ctx context.Context, botID string) ([]domain.MemoryFile, error) {
	return list(ctx, s.db, scanMemoryFile, `SELECT `+memoryFileCols+` FROM memory_files f
		WHERE f.bot_id IS NULL OR f.bot_id = ? ORDER BY f.bot_id IS NULL, f.path`, botID)
}

func (s *Store) MemoryFilesOfAllBots(ctx context.Context) ([]domain.MemoryFile, error) {
	return list(ctx, s.db, scanMemoryFile, `SELECT `+memoryFileCols+` FROM memory_files f
		WHERE f.bot_id IS NULL OR f.bot_id IN (SELECT id FROM bots WHERE deleted_at IS NULL) ORDER BY f.updated_at DESC, f.id DESC`)
}

type MemoryChange struct {
	Was, Now *domain.MemoryFile
}

func (s *Store) ChangeMemoryFiles(ctx context.Context, changes []MemoryChange) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		for _, c := range changes {
			if err := changeMemoryFile(ctx, tx, c); err != nil {
				return err
			}
		}
		return nil
	})
}

func changeMemoryFile(ctx context.Context, tx *sql.Tx, c MemoryChange) error {
	if c.Was == nil {
		return insertMemoryFile(ctx, tx, *c.Now)
	}
	const asItWas = ` WHERE id = ? AND path = ? AND content = ?`
	var res sql.Result
	var err error
	if c.Now == nil {
		res, err = tx.ExecContext(ctx, `DELETE FROM memory_files`+asItWas, c.Was.ID, c.Was.Path, c.Was.Content)
	} else {
		res, err = tx.ExecContext(ctx, `UPDATE memory_files SET bot_id = ?, path = ?, content = ?, updated_at = ?`+asItWas,
			c.Now.BotID, c.Now.Path, c.Now.Content, ms(c.Now.UpdatedAt), c.Was.ID, c.Was.Path, c.Was.Content)
	}
	if err = checkAffected(res, conflict(err)); err == ErrNotFound {
		return ErrConflict
	}
	return err
}

func insertMemoryFile(ctx context.Context, q queryer, f domain.MemoryFile) error {
	_, err := q.ExecContext(ctx, `INSERT INTO memory_files (id, bot_id, path, content, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)`,
		f.ID, f.BotID, f.Path, f.Content, ms(f.CreatedAt), ms(f.UpdatedAt))
	return conflict(err)
}

func (s *Store) CopyMemoryFiles(ctx context.Context, from, to string) error {
	files, err := s.MemoryFiles(ctx, from)
	if err != nil {
		return err
	}
	return s.tx(ctx, func(tx *sql.Tx) error {
		for _, f := range files {
			if f.BotID == nil {
				continue
			}
			f.ID, f.BotID = domain.NewID(), &to
			if err := insertMemoryFile(ctx, tx, f); err != nil {
				return err
			}
		}
		return nil
	})
}
