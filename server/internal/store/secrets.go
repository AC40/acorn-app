package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"acorn/internal/domain"
)

// ErrNoSealer is returned when a value must be sealed but no sealer is set.
var ErrNoSealer = errors.New("store: no sealer configured")

const secretCols = `id, name, label, description, bot_ids, value_hint, created_at, updated_at, last_used_at, use_count`

func scanSecret(sc interface{ Scan(...any) error }) (domain.Secret, error) {
	var x domain.Secret
	var bots sql.NullString
	var created, updated int64
	var used sql.NullInt64
	if err := sc.Scan(&x.ID, &x.Name, &x.Label, &x.Description, &bots, &x.ValueHint, &created, &updated, &used, &x.UseCount); err != nil {
		return x, notFound(err)
	}
	x.BotIDs = idsFromNull(bots)
	x.CreatedAt, x.UpdatedAt = fromMs(created), fromMs(updated)
	x.LastUsedAt = fromNullMs(used)
	return x, nil
}

func (s *Store) seal(v []byte) ([]byte, error) {
	if s.sealer == nil {
		return nil, ErrNoSealer
	}
	return s.sealer.Seal(v)
}

func (s *Store) open(v []byte) ([]byte, error) {
	if s.sealer == nil {
		return nil, ErrNoSealer
	}
	return s.sealer.Open(v)
}

// ValueHint helps the user tell which value is stored: the last two
// characters of a long value, e.g. "••••a1". A short value (most passwords)
// shows nothing: two of ten characters is too much to give away.
func ValueHint(v string) string {
	r := []rune(v)
	if len(r) < 20 {
		return "••••"
	}
	return "••••" + string(r[len(r)-2:])
}

// CreateSecret seals value and stores the secret.
func (s *Store) CreateSecret(ctx context.Context, x domain.Secret, value string) error {
	sealed, err := s.seal([]byte(value))
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO secrets (id, name, label, description, bot_ids, sealed, value_hint, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, x.ID, x.Name, x.Label, x.Description, nullableIDs(x.BotIDs), sealed,
		ValueHint(value), ms(x.CreatedAt), ms(x.UpdatedAt))
	if isUnique(err) {
		return ErrConflict
	}
	return err
}

// UpdateSecret writes metadata, and the value when value is not nil.
func (s *Store) UpdateSecret(ctx context.Context, x domain.Secret, value *string) error {
	err := s.tx(ctx, func(tx *sql.Tx) error {
		if err := checkAffected(tx.ExecContext(ctx, `UPDATE secrets SET name = ?, label = ?, description = ?, bot_ids = ?, updated_at = ? WHERE id = ?`,
			x.Name, x.Label, x.Description, nullableIDs(x.BotIDs), ms(x.UpdatedAt), x.ID)); err != nil {
			return err
		}
		if value == nil {
			return nil
		}
		sealed, err := s.seal([]byte(*value))
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE secrets SET sealed = ?, value_hint = ? WHERE id = ?`, sealed, ValueHint(*value), x.ID)
		return err
	})
	if isUnique(err) {
		return ErrConflict
	}
	return err
}

// Secret returns one secret by id or name.
func (s *Store) Secret(ctx context.Context, idOrName string) (domain.Secret, error) {
	return scanSecret(s.db.QueryRowContext(ctx, `SELECT `+secretCols+` FROM secrets WHERE id = ? OR name = ?`, idOrName, idOrName))
}

// Secrets lists all secrets by name.
func (s *Store) Secrets(ctx context.Context) ([]domain.Secret, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+secretCols+` FROM secrets ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.Secret{}
	for rows.Next() {
		x, err := scanSecret(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// DeleteSecret removes a secret.
func (s *Store) DeleteSecret(ctx context.Context, id string) error {
	return checkAffected(s.db.ExecContext(ctx, `DELETE FROM secrets WHERE id = ?`, id))
}

// SealedSecret is a secret as it is stored: the value stays encrypted.
type SealedSecret struct {
	domain.Secret
	sealed []byte
}

// SealedSecret reads a secret without opening its value (for undo).
func (s *Store) SealedSecret(ctx context.Context, id string) (SealedSecret, error) {
	x, err := s.Secret(ctx, id)
	if err != nil {
		return SealedSecret{}, err
	}
	out := SealedSecret{Secret: x}
	err = s.db.QueryRowContext(ctx, `SELECT sealed FROM secrets WHERE id = ?`, x.ID).Scan(&out.sealed)
	return out, notFound(err)
}

// PutBackSecret stores a deleted secret again as it was.
func (s *Store) PutBackSecret(ctx context.Context, x SealedSecret) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO secrets (id, name, label, description, bot_ids, sealed, value_hint, created_at, updated_at, last_used_at, use_count)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, x.ID, x.Name, x.Label, x.Description, nullableIDs(x.BotIDs), x.sealed,
		x.ValueHint, ms(x.CreatedAt), ms(x.UpdatedAt), msPtr(x.LastUsedAt), x.UseCount)
	if isUnique(err) {
		return ErrConflict
	}
	return err
}

// SecretValue opens the value of a secret (by id or name) and counts the use
// at time at. A zero at reads the value without counting a use (scrubbing).
func (s *Store) SecretValue(ctx context.Context, idOrName string, at time.Time) (string, error) {
	var id string
	var sealed []byte
	err := s.db.QueryRowContext(ctx, `SELECT id, sealed FROM secrets WHERE id = ? OR name = ?`, idOrName, idOrName).Scan(&id, &sealed)
	if err != nil {
		return "", notFound(err)
	}
	plain, err := s.open(sealed)
	if err != nil {
		return "", err
	}
	if !at.IsZero() {
		_, _ = s.db.ExecContext(ctx, `UPDATE secrets SET last_used_at = ?, use_count = use_count + 1 WHERE id = ?`, ms(at), id)
	}
	return string(plain), nil
}
