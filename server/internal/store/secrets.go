package store

import (
	"context"
	"database/sql"
	"slices"
	"time"

	"acorn/internal/domain"
)

const secretCols = `id, name, label, description, bot_ids, value_hint, created_at, updated_at, last_used_at, use_count`

func scanSecret(row scanner) (x domain.Secret, err error) {
	err = row.Scan(&x.ID, &x.Name, &x.Label, &x.Description, asJSON(&x.BotIDs), &x.ValueHint, asTime(&x.CreatedAt), asTime(&x.UpdatedAt),
		asOptionalTime(&x.LastUsedAt), &x.UseCount)
	return x, rowErr("secret", x.ID, err)
}

func ValueHint(v string) string {
	r := []rune(v)
	if len(r) < 20 {
		return "••••"
	}
	return "••••" + string(r[len(r)-2:])
}

func (s *Store) CreateSecret(ctx context.Context, x domain.Secret, value string, also ...string) error {
	sealed, err := s.seal([]byte(value))
	if err != nil {
		return err
	}
	err = s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO secrets (id, name, label, description, bot_ids, sealed, value_hint, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, x.ID, x.Name, x.Label, x.Description, jsonOrNull(x.BotIDs), sealed,
			ValueHint(value), ms(x.CreatedAt), ms(x.UpdatedAt)); err != nil {
			return err
		}
		return listSecret(ctx, tx, x.ID, slices.Concat(x.BotIDs, also))
	})
	return conflict(err)
}

func (s *Store) UpdateSecret(ctx context.Context, x domain.Secret, value *string) error {
	err := s.tx(ctx, func(tx *sql.Tx) error {
		old, err := scanSecret(tx.QueryRowContext(ctx, `SELECT `+secretCols+` FROM secrets WHERE id = ?`, x.ID))
		if err != nil {
			return err
		}
		if err := checkAffected(tx.ExecContext(ctx, `UPDATE secrets SET name = ?, label = ?, description = ?, bot_ids = ?, updated_at = ? WHERE id = ?`,
			x.Name, x.Label, x.Description, jsonOrNull(x.BotIDs), ms(x.UpdatedAt), x.ID)); err != nil {
			return err
		}
		if x.BotIDs != nil && (old.BotIDs == nil || !slices.Equal(old.BotIDs, x.BotIDs)) {
			if err := listSecret(ctx, tx, x.ID, x.BotIDs); err != nil {
				return err
			}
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
	return conflict(err)
}

func (s *Store) Secret(ctx context.Context, idOrName string) (domain.Secret, error) {
	return scanSecret(s.db.QueryRowContext(ctx, `SELECT `+secretCols+` FROM secrets WHERE id = ? OR name = ?`, idOrName, idOrName))
}

func (s *Store) Secrets(ctx context.Context) ([]domain.Secret, error) {
	return list(ctx, s.db, scanSecret, `SELECT `+secretCols+` FROM secrets ORDER BY name`)
}

func (s *Store) DeleteSecret(ctx context.Context, id string) error {
	return checkAffected(s.db.ExecContext(ctx, `DELETE FROM secrets WHERE id = ?`, id))
}

type SealedSecret struct {
	domain.Secret
	sealed []byte
}

func (s *Store) SealedSecret(ctx context.Context, id string) (SealedSecret, error) {
	x, err := s.Secret(ctx, id)
	if err != nil {
		return SealedSecret{}, err
	}
	out := SealedSecret{Secret: x}
	err = s.db.QueryRowContext(ctx, `SELECT sealed FROM secrets WHERE id = ?`, x.ID).Scan(&out.sealed)
	return out, notFound(err)
}

func (s *Store) PutBackSecret(ctx context.Context, x SealedSecret) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO secrets (id, name, label, description, bot_ids, sealed, value_hint, created_at, updated_at, last_used_at, use_count)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, x.ID, x.Name, x.Label, x.Description, jsonOrNull(x.BotIDs), x.sealed,
		x.ValueHint, ms(x.CreatedAt), ms(x.UpdatedAt), msPtr(x.LastUsedAt), x.UseCount)
	return conflict(err)
}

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
