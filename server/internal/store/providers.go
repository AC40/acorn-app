package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"

	"acorn/internal/domain"
)

const providerCols = `id, name, kind, base_url, models, key_sealed, key_hint, enabled, created_at, updated_at`

func scanProvider(row scanner) (p domain.Provider, err error) {
	var models string
	err = row.Scan(&p.ID, &p.Name, &p.Kind, &p.BaseURL, &models, &p.KeySealed, &p.KeyHint, &p.Enabled, asTime(&p.CreatedAt), asTime(&p.UpdatedAt))
	_ = json.Unmarshal([]byte(models), &p.Models)
	return p, rowErr("provider", p.ID, err)
}

func (s *Store) PutProvider(ctx context.Context, p domain.Provider, apiKey *string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO providers (id, name, kind, base_url, models, enabled, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT(id) DO UPDATE SET name = excluded.name, kind = excluded.kind,
			base_url = excluded.base_url, models = excluded.models, enabled = excluded.enabled, updated_at = excluded.updated_at`,
			p.ID, p.Name, p.Kind, p.BaseURL, string(domain.MustJSON(domain.NonNil(p.Models))), p.Enabled, ms(p.CreatedAt), ms(p.UpdatedAt)); err != nil {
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

func (s *Store) Provider(ctx context.Context, id string) (domain.Provider, error) {
	return scanProvider(s.db.QueryRowContext(ctx, `SELECT `+providerCols+` FROM providers WHERE id = ?`, id))
}

func (s *Store) Providers(ctx context.Context) ([]domain.Provider, error) {
	return list(ctx, s.db, scanProvider, `SELECT `+providerCols+` FROM providers ORDER BY created_at, id`)
}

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

func (s *Store) DeleteProvider(ctx context.Context, id string) error {
	return checkAffected(s.db.ExecContext(ctx, `DELETE FROM providers WHERE id = ?`, id))
}
