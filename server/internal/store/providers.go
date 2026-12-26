package store

import (
	"context"
	"database/sql"
	"strings"

	"acorn/internal/domain"
)

const providerCols = `id, name, kind, base_url, key_sealed, key_hint, enabled, created_at, updated_at`

func scanProvider(row scanner) (p domain.Provider, err error) {
	err = row.Scan(&p.ID, &p.Name, &p.Kind, &p.BaseURL, &p.KeySealed, &p.KeyHint, &p.Enabled, asTime(&p.CreatedAt), asTime(&p.UpdatedAt))
	return p, rowErr("provider", p.ID, err)
}

// PutProvider creates or replaces a provider. apiKey nil keeps the stored key.
func (s *Store) PutProvider(ctx context.Context, p domain.Provider, apiKey *string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO providers (id, name, kind, base_url, enabled, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?) ON CONFLICT(id) DO UPDATE SET name = excluded.name, kind = excluded.kind,
			base_url = excluded.base_url, enabled = excluded.enabled, updated_at = excluded.updated_at`,
			p.ID, p.Name, p.Kind, p.BaseURL, p.Enabled, ms(p.CreatedAt), ms(p.UpdatedAt)); err != nil {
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
	return list(ctx, s.db, scanProvider, `SELECT `+providerCols+` FROM providers ORDER BY created_at, id`)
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
