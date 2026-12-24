package store

import (
	"context"
	"database/sql"
	"time"

	"acorn/internal/domain"
)

// --- settings ---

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
	_, err := s.db.ExecContext(ctx,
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

// --- devices ---

const deviceCols = `id, name, platform, created_at, last_seen_at, computer`

func scanDevice(sc interface{ Scan(...any) error }) (domain.Device, error) {
	var d domain.Device
	var created, seen int64
	var comp sql.NullString
	if err := sc.Scan(&d.ID, &d.Name, &d.Platform, &created, &seen, &comp); err != nil {
		return d, notFound(err)
	}
	d.CreatedAt, d.LastSeenAt = fromMs(created), fromMs(seen)
	if comp.Valid {
		var c domain.ComputerCapabilities
		if err := fromJSON(comp.String, &c); err == nil {
			d.Computer = &c
		}
	}
	return d, nil
}

// CreateDevice stores a device with the hash of its token.
func (s *Store) CreateDevice(ctx context.Context, d domain.Device, tokenHash string) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO devices (id, name, platform, token_hash, created_at, last_seen_at) VALUES (?, ?, ?, ?, ?, ?)`,
		d.ID, d.Name, d.Platform, tokenHash, ms(d.CreatedAt), ms(d.LastSeenAt))
	return err
}

// DeviceByTokenHash finds the device of a token.
func (s *Store) DeviceByTokenHash(ctx context.Context, hash string) (domain.Device, error) {
	return scanDevice(s.db.QueryRowContext(ctx, `SELECT `+deviceCols+` FROM devices WHERE token_hash = ?`, hash))
}

// Device returns one device.
func (s *Store) Device(ctx context.Context, id string) (domain.Device, error) {
	return scanDevice(s.db.QueryRowContext(ctx, `SELECT `+deviceCols+` FROM devices WHERE id = ?`, id))
}

// Devices lists all devices, oldest first.
func (s *Store) Devices(ctx context.Context) ([]domain.Device, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+deviceCols+` FROM devices ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.Device{}
	for rows.Next() {
		d, err := scanDevice(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// DeleteDevice revokes a device.
func (s *Store) DeleteDevice(ctx context.Context, id string) error {
	return checkAffected(s.db.ExecContext(ctx, `DELETE FROM devices WHERE id = ?`, id))
}

// TouchDevice updates last_seen_at.
func (s *Store) TouchDevice(ctx context.Context, id string, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE devices SET last_seen_at = ? WHERE id = ?`, ms(at), id)
	return err
}

// DevicePatch changes a device.
type DevicePatch struct {
	Name      *string
	Computer  *domain.ComputerCapabilities
	PushToken *string
}

// UpdateDevice applies a patch.
func (s *Store) UpdateDevice(ctx context.Context, id string, p DevicePatch) (domain.Device, error) {
	err := s.tx(ctx, func(tx *sql.Tx) error {
		if p.Name != nil {
			if err := checkAffected(tx.ExecContext(ctx, `UPDATE devices SET name = ? WHERE id = ?`, *p.Name, id)); err != nil {
				return err
			}
		}
		if p.Computer != nil {
			if err := checkAffected(tx.ExecContext(ctx, `UPDATE devices SET computer = ? WHERE id = ?`, toJSON(p.Computer), id)); err != nil {
				return err
			}
		}
		if p.PushToken != nil {
			if err := checkAffected(tx.ExecContext(ctx, `UPDATE devices SET push_token = ? WHERE id = ?`, *p.PushToken, id)); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return domain.Device{}, err
	}
	return s.Device(ctx, id)
}

// --- pairing codes ---

// CreatePairingCode stores a code valid until expiresAt.
func (s *Store) CreatePairingCode(ctx context.Context, code string, expiresAt time.Time) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO pairing_codes (code, created_at, expires_at) VALUES (?, ?, ?)`,
		code, ms(domain.Now()), ms(expiresAt))
	if isUnique(err) {
		return ErrConflict
	}
	return err
}

// UsePairingCode marks a code used. It returns ErrNotFound when the code is
// unknown, used, or expired.
func (s *Store) UsePairingCode(ctx context.Context, code string, now time.Time) error {
	return checkAffected(s.db.ExecContext(ctx,
		`UPDATE pairing_codes SET used_at = ? WHERE code = ? AND used_at IS NULL AND expires_at > ?`,
		ms(now), code, ms(now)))
}

// PrunePairingCodes deletes expired and used codes.
func (s *Store) PrunePairingCodes(ctx context.Context, now time.Time) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM pairing_codes WHERE expires_at <= ? OR used_at IS NOT NULL`, ms(now))
	return err
}
