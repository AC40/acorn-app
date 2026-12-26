package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"
)

// migrationAppleData: what each device offers of its owner's Apple data, and
// which kinds each bot may use (internal/apple). A device that is removed
// takes its row with it.
const migrationAppleData = `
CREATE TABLE apple_devices (
	device_id  TEXT PRIMARY KEY,
	report     TEXT NOT NULL,
	updated_at INTEGER NOT NULL
);
CREATE TABLE apple_grants (
	bot_id     TEXT NOT NULL,
	kind       TEXT NOT NULL,
	created_at INTEGER NOT NULL,
	PRIMARY KEY (bot_id, kind)
);
CREATE TRIGGER apple_devices_gone AFTER DELETE ON devices BEGIN
	DELETE FROM apple_devices WHERE device_id = old.id;
END;
`

// AppleReport is the stored report of one device.
type AppleReport struct {
	DeviceID  string
	Report    json.RawMessage
	UpdatedAt time.Time
}

// SetAppleReport stores what a device offers.
func (s *Store) SetAppleReport(ctx context.Context, deviceID string, report json.RawMessage, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO apple_devices (device_id, report, updated_at) VALUES (?, ?, ?)
		ON CONFLICT(device_id) DO UPDATE SET report = excluded.report, updated_at = excluded.updated_at`,
		deviceID, string(report), ms(at))
	return err
}

// AppleReports returns the reports of all devices.
func (s *Store) AppleReports(ctx context.Context) ([]AppleReport, error) {
	return list(ctx, s.db, func(row scanner) (r AppleReport, err error) {
		err = row.Scan(&r.DeviceID, (*[]byte)(&r.Report), asTime(&r.UpdatedAt))
		return r, err
	}, `SELECT device_id, report, updated_at FROM apple_devices ORDER BY device_id`)
}

// AppleGrants returns the kinds of data each bot may use, by bot id.
func (s *Store) AppleGrants(ctx context.Context) (map[string][]string, error) {
	out := map[string][]string{}
	return out, each(ctx, s.db, func(row scanner) error {
		var bot, kind string
		err := row.Scan(&bot, &kind)
		out[bot] = append(out[bot], kind)
		return err
	}, `SELECT g.bot_id, g.kind FROM apple_grants g JOIN bots b ON b.id = g.bot_id
		WHERE b.deleted_at IS NULL ORDER BY g.bot_id, g.kind`)
}

// SetAppleGrants replaces the kinds a bot may use.
func (s *Store) SetAppleGrants(ctx context.Context, botID string, kinds []string, at time.Time) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM apple_grants WHERE bot_id = ?`, botID); err != nil {
			return err
		}
		for _, k := range kinds {
			if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO apple_grants (bot_id, kind, created_at) VALUES (?, ?, ?)`, botID, k, ms(at)); err != nil {
				return err
			}
		}
		return nil
	})
}
