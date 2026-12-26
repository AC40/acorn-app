package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"modernc.org/sqlite"
)

// SchemaLatest is the schema version this build makes.
func SchemaLatest() int { return len(migrations) }

// Snapshot writes a consistent copy of a database file to dst (which must
// not exist) with SQLite's online backup. The source can be in use: writers
// go on, and the copy is the state of one moment. The copy is checked.
func Snapshot(ctx context.Context, src, dst string) error {
	if _, err := os.Stat(src); err != nil {
		return err
	}
	if _, err := os.Lstat(dst); err == nil {
		return fmt.Errorf("%s exists already", dst)
	}
	// SQLite makes files that others may read; this one is ours alone.
	f, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	f.Close()
	db, err := openRaw(src, "query_only(1)")
	if err != nil {
		return err
	}
	defer db.Close()
	conn, err := db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("open the database: %w", err)
	}
	defer conn.Close()
	err = conn.Raw(func(c any) error {
		b, ok := c.(interface {
			NewBackup(string) (*sqlite.Backup, error)
		})
		if !ok {
			return errors.New("the database driver cannot make backups")
		}
		bk, err := b.NewBackup(fileURI(dst))
		if err != nil {
			return err
		}
		more, err := bk.Step(-1) // all pages in one read, so no writer can restart it
		if ferr := bk.Finish(); err == nil {
			err = ferr
		}
		if err == nil && more {
			err = errors.New("the copy is not complete")
		}
		return err
	})
	if err != nil {
		return fmt.Errorf("copy the database: %w", err)
	}
	return CheckFile(ctx, dst)
}

// CheckFile runs SQLite's integrity check on a database file.
func CheckFile(ctx context.Context, path string) error {
	db, err := openRaw(path)
	if err != nil {
		return err
	}
	defer db.Close()
	var res string
	if err := db.QueryRowContext(ctx, `PRAGMA quick_check(1)`).Scan(&res); err != nil {
		return fmt.Errorf("check the database: %w", err)
	}
	if res != "ok" {
		return fmt.Errorf("the database is damaged: %s", res)
	}
	return nil
}

func fileURI(path string) string {
	return (&url.URL{Scheme: "file", OmitHost: true, Path: path}).String()
}

func openRaw(path string, pragmas ...string) (*sql.DB, error) {
	q := url.Values{}
	q.Add("_pragma", "busy_timeout(10000)")
	for _, p := range pragmas {
		q.Add("_pragma", p)
	}
	db, err := sql.Open("sqlite", fileURI(path)+"?"+q.Encode())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

// Totals counts what a person would look for after a restore.
type Totals struct {
	Bots     int `json:"bots"`
	Groups   int `json:"groups"`
	Messages int `json:"messages"`
	Routines int `json:"routines"`
	Memories int `json:"memories"`
	Pages    int `json:"pages"`
	Secrets  int `json:"secrets"`
}

// CountFile reads the totals and the schema version of a database file.
func CountFile(ctx context.Context, path string) (Totals, int, error) {
	db, err := openRaw(path)
	if err != nil {
		return Totals{}, 0, err
	}
	defer db.Close()
	var t Totals
	var v int
	err = db.QueryRowContext(ctx, `SELECT
		(SELECT version FROM schema_version),
		(SELECT COUNT(*) FROM bots WHERE deleted_at IS NULL),
		(SELECT COUNT(*) FROM groups WHERE deleted_at IS NULL),
		(SELECT COUNT(*) FROM items WHERE kind IN ('user_message', 'assistant_message', 'bot_message')),
		(SELECT COUNT(*) FROM routines WHERE deleted_at IS NULL AND bot_id IN (SELECT id FROM bots WHERE deleted_at IS NULL)),
		(SELECT COUNT(*) FROM memories WHERE deleted_at IS NULL),
		(SELECT COUNT(*) FROM pages),
		(SELECT COUNT(*) FROM secrets)`).Scan(&v, &t.Bots, &t.Groups, &t.Messages, &t.Routines, &t.Memories, &t.Pages, &t.Secrets)
	return t, v, err
}

// sealedColumns are all columns with encrypted values. Encrypted settings are
// in sealedSettings.
var sealedColumns = [][2]string{{"secrets", "sealed"}, {"connections", "oauth_sealed"}, {"providers", "key_sealed"},
	{"routine_triggers", "key_sealed"}, {"routine_triggers", "signing_sealed"}, {"event_accounts", "sealed"},
	{"mail_accounts", "sealed"}, {"forgotten", "words"}}

// CheckSealed opens every encrypted value with the store's key and returns
// how many there are and how many could not be opened. No value leaves it.
func (s *Store) CheckSealed(ctx context.Context) (total, broken int, err error) {
	for _, c := range sealedColumns {
		if err := s.checkColumn(ctx, c[0], c[1], &total, &broken); err != nil {
			return total, broken, err
		}
	}
	settings, err := s.SettingsWithPrefix(ctx, "")
	if err != nil {
		return total, broken, err
	}
	for key, raw := range settings {
		if raw == "" || !isSealedSetting(key) {
			continue
		}
		total++
		if _, err := s.OpenSetting(ctx, key); err != nil {
			broken++
		}
	}
	return total, broken, nil
}

func (s *Store) checkColumn(ctx context.Context, table, column string, total, broken *int) error {
	return each(ctx, s.db, func(row scanner) error {
		var b []byte
		if err := row.Scan(&b); err != nil {
			return err
		}
		*total++
		if _, err := s.open(b); err != nil {
			*broken++
		}
		return nil
	}, `SELECT `+column+` FROM `+table+` WHERE length(`+column+`) > 0`)
}

// keepSettings are settings of the running server that a restore does not
// turn back: its backups and what it knows of its own state.
const keepSettings = `(key LIKE 'backup:%' OR key LIKE 'server_disk:%')`

// SettleRestored makes a restored database ready to run now. What was under
// way at the time of the backup is ended, so that nothing old starts; paths
// follow the data folder; and the devices are those of the running server
// (current, "" when there is none): one that was removed after the backup
// does not come back, and one that was added stays signed in.
func (s *Store) SettleRestored(ctx context.Context, now time.Time, oldDir, newDir, current string) error {
	// ATTACH belongs to one connection and cannot run in a transaction.
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	if current != "" {
		if _, err := conn.ExecContext(ctx, `ATTACH DATABASE ? AS cur`, fileURI(current)); err != nil {
			return fmt.Errorf("read the devices of this server: %w", err)
		}
		defer conn.ExecContext(context.WithoutCancel(ctx), `DETACH DATABASE cur`)
	}
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	at := ms(now)
	type step struct {
		q    string
		args []any
	}
	steps := []step{
		{`UPDATE items SET status = 'cancelled', updated_at = ? WHERE status IN ('queued', 'streaming')`, []any{at}},
		{`UPDATE turns SET status = 'cancelled', error = 'the server went back to a backup', finished_at = ? WHERE status = 'running'`, []any{at}},
		{`UPDATE routine_runs SET status = 'skipped', reason = 'The server went back to a backup before this run ended.', finished_at = ? WHERE status = 'running'`, []any{at}},
		{`UPDATE tasks SET state = 'stopped', stopped_by = 'user', error = 'The server went back to a backup.', finished_at = ?, updated_at = ? WHERE state IN ('queued', 'running')`, []any{at, at}},
		// Results nobody was told of would start a turn.
		{`UPDATE tasks SET delivered_at = ? WHERE delivered_at IS NULL`, []any{at}},
		{`UPDATE page_action_runs SET state = 'failed', detail = 'The server went back to a backup.', finished_at = ? WHERE state = 'running'`, []any{at}},
		{`DELETE FROM pairing_codes`, nil},
	}
	if oldDir != "" && oldDir != newDir {
		steps = append(steps, step{`UPDATE uploads SET path = ? || substr(path, ?) WHERE substr(path, 1, ?) = ?`,
			[]any{newDir, len([]rune(oldDir)) + 1, len([]rune(oldDir)) + 1, oldDir + string(filepath.Separator)}})
	}
	if current != "" {
		steps = append(steps,
			step{`DELETE FROM devices`, nil},
			step{`DELETE FROM apple_devices`, nil},
			step{`INSERT INTO devices SELECT * FROM cur.devices`, nil},
			step{`INSERT INTO apple_devices SELECT * FROM cur.apple_devices`, nil},
			step{`INSERT INTO pairing_codes SELECT * FROM cur.pairing_codes`, nil},
			step{`DELETE FROM settings WHERE ` + keepSettings, nil},
			step{`INSERT OR REPLACE INTO settings SELECT * FROM cur.settings WHERE ` + keepSettings, nil},
		)
	}
	for _, st := range steps {
		if _, err := tx.ExecContext(ctx, st.q, st.args...); err != nil {
			return fmt.Errorf("make the backup ready (%s): %w", strings.Join(strings.Fields(st.q)[:3], " "), err)
		}
	}
	return tx.Commit()
}

// Checkpoint moves everything into the main database file, so that it can
// be moved alone once the store is closed.
func (s *Store) Checkpoint(ctx context.Context) error {
	var busy, log, moved int
	if err := s.db.QueryRowContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`).Scan(&busy, &log, &moved); err != nil {
		return err
	}
	if busy != 0 {
		return errors.New("the database is still in use")
	}
	return nil
}
