package store

import (
	"context"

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

const eventAccounts = `SELECT id, 'email', address, address, user, imap_host, imap_port, hint, created_at FROM mail_accounts`

func scanEventAccount(row scanner) (a domain.EventAccount, err error) {
	err = row.Scan(&a.ID, &a.Source, &a.Name, &a.Address, &a.User, &a.Host, &a.Port, &a.Hint, asTime(&a.CreatedAt))
	return a, rowErr("event account", a.ID, err)
}

func (s *Store) EventAccounts(ctx context.Context) ([]domain.EventAccount, error) {
	return list(ctx, s.db, scanEventAccount, eventAccounts+` ORDER BY created_at, id`)
}

func (s *Store) EventAccount(ctx context.Context, id string) (domain.EventAccount, error) {
	return scanEventAccount(s.db.QueryRowContext(ctx, eventAccounts+` WHERE id = ?`, id))
}
