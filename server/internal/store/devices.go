package store

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"time"

	"acorn/internal/domain"
)

const deviceCols = `id, name, platform, created_at, last_seen_at, computer, rights`

func scanDevice(row scanner) (d domain.Device, err error) {
	err = row.Scan(&d.ID, &d.Name, &d.Platform, asTime(&d.CreatedAt), asTime(&d.LastSeenAt), asJSON(&d.Computer), &d.Rights)
	return d, rowErr("device", d.ID, err)
}

func (s *Store) CreateDevice(ctx context.Context, d domain.Device, tokenHash string) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO devices (id, name, platform, token_hash, created_at, last_seen_at, rights) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		d.ID, d.Name, d.Platform, tokenHash, ms(d.CreatedAt), ms(d.LastSeenAt), d.Rights)
	return err
}

func (s *Store) DeviceByTokenHash(ctx context.Context, hash string) (domain.Device, error) {
	return scanDevice(s.db.QueryRowContext(ctx, `SELECT `+deviceCols+` FROM devices WHERE token_hash = ?`, hash))
}

func (s *Store) DeviceTokenHash(ctx context.Context, id string) (hash string, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT token_hash FROM devices WHERE id = ?`, id).Scan(&hash)
	return hash, rowErr("device", id, err)
}

func (s *Store) Device(ctx context.Context, id string) (domain.Device, error) {
	return scanDevice(s.db.QueryRowContext(ctx, `SELECT `+deviceCols+` FROM devices WHERE id = ?`, id))
}

func (s *Store) Devices(ctx context.Context) ([]domain.Device, error) {
	return list(ctx, s.db, scanDevice, `SELECT `+deviceCols+` FROM devices ORDER BY created_at`)
}

func (s *Store) DeleteDevice(ctx context.Context, id string) error {
	return checkAffected(s.db.ExecContext(ctx, `DELETE FROM devices WHERE id = ?`, id))
}

func (s *Store) TouchDevice(ctx context.Context, id string, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE devices SET last_seen_at = ? WHERE id = ?`, ms(at), id)
	return err
}

type DevicePatch struct {
	Name     *string
	Computer *domain.ComputerCapabilities
}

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
		return nil
	})
	if err != nil {
		return domain.Device{}, err
	}
	return s.Device(ctx, id)
}

var ErrLastDevice = errors.New("store: the last device with every right")

func (s *Store) SetDeviceRights(ctx context.Context, id string, rights domain.Rights) (domain.Device, error) {
	err := s.tx(ctx, func(tx *sql.Tx) error {
		if rights != domain.RightsAll {
			var others int
			if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM devices WHERE rights = ? AND id <> ?`, domain.RightsAll, id).Scan(&others); err != nil {
				return err
			}
			if others == 0 {
				return ErrLastDevice
			}
			if _, err := tx.ExecContext(ctx, `UPDATE devices SET computer = NULL WHERE id = ?`, id); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM apple_devices WHERE device_id = ?`, id); err != nil {
				return err
			}
		}
		return checkAffected(tx.ExecContext(ctx, `UPDATE devices SET rights = ? WHERE id = ?`, rights, id))
	})
	if err != nil {
		return domain.Device{}, err
	}
	return s.Device(ctx, id)
}

func (s *Store) DeleteIdleDevices(ctx context.Context, before time.Time, online []string) ([]string, error) {
	all, err := s.Devices(ctx)
	if err != nil {
		return nil, err
	}
	keep := ""
	var last time.Time
	for _, d := range all {
		seen := d.LastSeenAt
		if slices.Contains(online, d.ID) {
			seen = domain.Now()
		}
		if d.Rights == domain.RightsAll && (keep == "" || seen.After(last)) {
			keep, last = d.ID, seen
		}
	}
	var gone []string
	for _, d := range all {
		if d.ID == keep || !d.LastSeenAt.Before(before) || slices.Contains(online, d.ID) {
			continue
		}
		res, err := s.db.ExecContext(ctx, `DELETE FROM devices WHERE id = ? AND last_seen_at < ?`, d.ID, ms(before))
		if err != nil {
			return gone, err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			gone = append(gone, d.ID)
		}
	}
	return gone, nil
}

func (s *Store) CreatePairingCode(ctx context.Context, code string, rights domain.Rights, expiresAt time.Time) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO pairing_codes (code, created_at, expires_at, rights) VALUES (?, ?, ?, ?)`,
		code, ms(domain.Now()), ms(expiresAt), rights)
	return conflict(err)
}

func (s *Store) UsePairingCode(ctx context.Context, code string, now time.Time) (rights domain.Rights, err error) {
	err = s.db.QueryRowContext(ctx,
		`UPDATE pairing_codes SET used_at = ? WHERE code = ? AND used_at IS NULL AND expires_at > ? RETURNING rights`,
		ms(now), code, ms(now)).Scan(&rights)
	return rights, notFound(err)
}

func (s *Store) PrunePairingCodes(ctx context.Context, now time.Time) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM pairing_codes WHERE expires_at <= ? OR used_at IS NOT NULL`, ms(now))
	return err
}
