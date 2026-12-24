package store

import (
	"context"
	"time"

	"acorn/internal/domain"
)

const eventAccountsMigration = `
CREATE TABLE event_accounts (
	id         TEXT PRIMARY KEY,
	source     TEXT NOT NULL,
	name       TEXT NOT NULL,
	address    TEXT NOT NULL DEFAULT '',
	user       TEXT NOT NULL DEFAULT '',
	host       TEXT NOT NULL DEFAULT '',
	port       INTEGER NOT NULL DEFAULT 0,
	secret_id  TEXT NOT NULL DEFAULT '',
	hint       TEXT NOT NULL DEFAULT '',
	sealed     BLOB,
	created_at INTEGER NOT NULL
);
`

// allEventAccounts is every sign-in a trigger can use: those of
// event_accounts and the mailboxes (mail_accounts.go).
const allEventAccounts = `(SELECT id, source, name, address, user, host, port, secret_id, hint, created_at FROM event_accounts
	UNION ALL SELECT id, 'email', address, address, user, imap_host, imap_port, '', hint, created_at FROM mail_accounts)`

const eventAccountCols = `id, source, name, address, user, host, port, secret_id, hint, created_at`

func scanEventAccount(sc interface{ Scan(...any) error }) (domain.EventAccount, error) {
	var a domain.EventAccount
	var created int64
	err := sc.Scan(&a.ID, &a.Source, &a.Name, &a.Address, &a.User, &a.Host, &a.Port, &a.SecretID, &a.Hint, &created)
	a.CreatedAt = fromMs(created)
	return a, notFound(err)
}

// EventAccounts lists the sign-ins to event sources, the oldest first. The
// mailboxes are among them.
func (s *Store) EventAccounts(ctx context.Context) ([]domain.EventAccount, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+eventAccountCols+` FROM `+allEventAccounts+` ORDER BY created_at, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.EventAccount{}
	for rows.Next() {
		a, err := scanEventAccount(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// EventAccount returns one sign-in.
func (s *Store) EventAccount(ctx context.Context, id string) (domain.EventAccount, error) {
	return scanEventAccount(s.db.QueryRowContext(ctx, `SELECT `+eventAccountCols+` FROM `+allEventAccounts+` WHERE id = ?`, id))
}

// SaveEventAccount creates or replaces a sign-in. secret is its password or
// token; it is empty when SecretID names a stored secret. Mailboxes are saved
// with SaveMailAccount.
func (s *Store) SaveEventAccount(ctx context.Context, a domain.EventAccount, secret string) error {
	var sealed []byte
	if secret != "" {
		var err error
		if sealed, err = s.seal([]byte(secret)); err != nil {
			return err
		}
	}
	_, err := s.db.ExecContext(ctx, `INSERT OR REPLACE INTO event_accounts (`+eventAccountCols+`, sealed) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		a.ID, a.Source, a.Name, a.Address, a.User, a.Host, a.Port, a.SecretID, a.Hint, ms(a.CreatedAt), sealed)
	return err
}

// EventAccountSecret returns the password or token of a sign-in.
func (s *Store) EventAccountSecret(ctx context.Context, a domain.EventAccount) (string, error) {
	if a.SecretID != "" {
		sec, err := s.Secret(ctx, a.SecretID)
		if err != nil {
			return "", err
		}
		return s.SecretValue(ctx, sec.ID, time.Time{})
	}
	var sealed []byte
	if err := s.db.QueryRowContext(ctx, `SELECT sealed FROM event_accounts WHERE id = ?`, a.ID).Scan(&sealed); err != nil {
		return "", notFound(err)
	}
	b, err := s.open(sealed)
	return string(b), err
}

// DeleteEventAccount forgets a sign-in.
func (s *Store) DeleteEventAccount(ctx context.Context, id string) error {
	return checkAffected(s.db.ExecContext(ctx, `DELETE FROM event_accounts WHERE id = ?`, id))
}
