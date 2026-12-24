package store

import (
	"context"
	"database/sql"
	"time"

	"acorn/internal/domain"
)

// KeepInstructionVersions is how many versions of a bot's instructions are
// kept, the current one included.
const KeepInstructionVersions = 100

// instructionsMigration keeps every version of a bot's instructions. What a
// bot has today becomes its first version (nobody knows who wrote it).
const instructionsMigration = `
CREATE TABLE instruction_versions (
	bot_id        TEXT NOT NULL,
	version       INTEGER NOT NULL,
	text          TEXT NOT NULL,
	author        TEXT NOT NULL,
	author_id     TEXT NOT NULL DEFAULT '',
	author_name   TEXT NOT NULL DEFAULT '',
	restored_from INTEGER,
	created_at    INTEGER NOT NULL,
	PRIMARY KEY (bot_id, version)
);
INSERT INTO instruction_versions (bot_id, version, text, author, created_at)
	SELECT id, 1, instructions, 'unknown', updated_at FROM bots;
`

// AddInstructionVersion records text as the newest version of a bot's
// instructions. Nothing is added when it is what the newest version says.
func (s *Store) AddInstructionVersion(ctx context.Context, botID, text string, by domain.InstructionAuthor, restoredFrom *int, at time.Time) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		var last int
		var cur string
		err := tx.QueryRowContext(ctx, `SELECT version, text FROM instruction_versions WHERE bot_id = ? ORDER BY version DESC LIMIT 1`, botID).Scan(&last, &cur)
		if err != nil && err != sql.ErrNoRows {
			return err
		}
		if err == nil && cur == text {
			return nil
		}
		var from any
		if restoredFrom != nil {
			from = *restoredFrom
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO instruction_versions (bot_id, version, text, author, author_id, author_name, restored_from, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, botID, last+1, text, by.Kind, by.ID, by.Name, from, ms(at)); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM instruction_versions WHERE bot_id = ? AND version <= ?`, botID, last+1-KeepInstructionVersions)
		return err
	})
}

// InstructionVersions lists the versions of a bot's instructions, newest first.
func (s *Store) InstructionVersions(ctx context.Context, botID string) ([]domain.InstructionVersion, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT version, text, author, author_id, author_name, restored_from, created_at
		FROM instruction_versions WHERE bot_id = ? ORDER BY version DESC`, botID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.InstructionVersion{}
	for rows.Next() {
		var v domain.InstructionVersion
		var from sql.NullInt64
		var at int64
		if err := rows.Scan(&v.Version, &v.Text, &v.Author.Kind, &v.Author.ID, &v.Author.Name, &from, &at); err != nil {
			return nil, err
		}
		if from.Valid {
			n := int(from.Int64)
			v.RestoredFrom = &n
		}
		v.CreatedAt = fromMs(at)
		out = append(out, v)
	}
	return out, rows.Err()
}
