package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// Setting returns a setting value, or "" when it is not set.
func (s *Store) Setting(ctx context.Context, key string) (string, error) {
	var v string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&v)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return v, err
}

// SetSetting stores a setting value.
func (s *Store) SetSetting(ctx context.Context, key, value string) error {
	return setSetting(ctx, s.db, key, value)
}

// SetSettings stores several settings: all of them or none. Those of
// sealedSettings are stored encrypted.
func (s *Store) SetSettings(ctx context.Context, values map[string]string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		for key, value := range values {
			if value != "" && isSealedSetting(key) {
				b, err := s.seal([]byte(value))
				if err != nil {
					return err
				}
				value = toJSON(b)
			}
			if err := setSetting(ctx, tx, key, value); err != nil {
				return err
			}
		}
		return nil
	})
}

func setSetting(ctx context.Context, q queryer, key, value string) error {
	_, err := q.ExecContext(ctx,
		`INSERT INTO settings (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
		key, value)
	return err
}

// DeleteSetting removes a setting.
func (s *Store) DeleteSetting(ctx context.Context, key string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM settings WHERE key = ?`, key)
	return err
}

// SetSettingIfMissing stores a value only when the key is not set and
// returns the value now stored.
func (s *Store) SetSettingIfMissing(ctx context.Context, key, value string) (string, error) {
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO settings (key, value) VALUES (?, ?) ON CONFLICT(key) DO NOTHING`, key, value); err != nil {
		return "", err
	}
	return s.Setting(ctx, key)
}

// SettingsWithPrefix returns every setting whose key starts with prefix,
// by key.
func (s *Store) SettingsWithPrefix(ctx context.Context, prefix string) (map[string]string, error) {
	out := map[string]string{}
	return out, each(ctx, s.db, func(row scanner) error {
		var k, v string
		err := row.Scan(&k, &v)
		out[k] = v
		return err
	}, `SELECT key, value FROM settings WHERE substr(key, 1, length(?1)) = ?1`, prefix)
}

// TakeSetting deletes a setting and says whether it was there. Of several
// callers only one gets true.
func (s *Store) TakeSetting(ctx context.Context, key string) (bool, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM settings WHERE key = ?`, key)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// sealedSettings are the settings that are stored encrypted. One that ends
// with ":" stands for all keys that start with it.
var sealedSettings = []string{"meetings_joiner", "meetings_feeds", "meetings_cal", "ntfy_token", "voice_print",
	"calendar_account:", "backup:offsite_secrets"}

func isSealedSetting(key string) bool {
	return slices.ContainsFunc(sealedSettings, func(s string) bool {
		return key == s || strings.HasSuffix(s, ":") && strings.HasPrefix(key, s)
	})
}

// SealSetting stores a secret of a feature encrypted; "" removes it. It takes
// only a key of sealedSettings: a restore checks those.
func (s *Store) SealSetting(ctx context.Context, key, value string) error {
	if !isSealedSetting(key) {
		return fmt.Errorf("store: %q is not one of the sealed settings", key)
	}
	return s.SetSettings(ctx, map[string]string{key: value})
}

// ErrCannotOpen: a sealed setting is there, but not with the key of this
// server, as after a restore.
var ErrCannotOpen = errors.New("store: this setting cannot be opened")

// OpenSetting reads what SealSetting stored ("" when there is nothing).
func (s *Store) OpenSetting(ctx context.Context, key string) (string, error) {
	raw, err := s.Setting(ctx, key)
	if err != nil || raw == "" {
		return "", err
	}
	var b []byte
	if err := json.Unmarshal([]byte(raw), &b); err != nil {
		return "", fmt.Errorf("%w: %w", ErrCannotOpen, err)
	}
	v, err := s.open(b)
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrCannotOpen, err)
	}
	return string(v), nil
}
