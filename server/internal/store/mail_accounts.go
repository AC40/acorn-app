package store

import (
	"context"
	"time"

	"acorn/internal/domain"
)

// mailAccountsMigration makes mailboxes accounts of their own. Those that
// triggers read so far move over with the same id and the same sealed
// password, so that no trigger notices and the user is not asked again.
const mailAccountsMigration = `
CREATE TABLE mail_accounts (
	id            TEXT PRIMARY KEY,
	address       TEXT NOT NULL,
	name          TEXT NOT NULL DEFAULT '',
	from_name     TEXT NOT NULL DEFAULT '',
	user          TEXT NOT NULL DEFAULT '',
	auth          TEXT NOT NULL DEFAULT 'password',
	imap_host     TEXT NOT NULL DEFAULT '',
	imap_port     INTEGER NOT NULL DEFAULT 0,
	imap_security TEXT NOT NULL DEFAULT 'tls',
	smtp_host     TEXT NOT NULL DEFAULT '',
	smtp_port     INTEGER NOT NULL DEFAULT 0,
	smtp_security TEXT NOT NULL DEFAULT 'tls',
	sending       TEXT NOT NULL DEFAULT '',
	bot_ids       TEXT NOT NULL DEFAULT '[]',
	hint          TEXT NOT NULL DEFAULT '',
	sealed        BLOB,
	created_at    INTEGER NOT NULL,
	updated_at    INTEGER NOT NULL
);
INSERT INTO mail_accounts (id, address, user, imap_host, imap_port, hint, sealed, created_at, updated_at)
	SELECT id, address, user, host, CASE port WHEN 0 THEN 993 ELSE port END, hint, sealed, created_at, created_at
	FROM event_accounts WHERE source = 'email';
DELETE FROM event_accounts WHERE source = 'email';
CREATE TABLE mail_outbox (
	id         TEXT PRIMARY KEY,
	account_id TEXT NOT NULL,
	bot_id     TEXT NOT NULL DEFAULT '',
	message_id TEXT NOT NULL,
	ask_hash   TEXT NOT NULL,
	sent_hash  TEXT NOT NULL,
	recipients TEXT NOT NULL DEFAULT '[]',
	subject    TEXT NOT NULL DEFAULT '',
	state      TEXT NOT NULL,
	detail     TEXT NOT NULL DEFAULT '',
	created_at INTEGER NOT NULL,
	updated_at INTEGER NOT NULL
);
CREATE INDEX mail_outbox_account ON mail_outbox(account_id, created_at);
`

const mailAccountCols = `id, address, name, from_name, user, auth, imap_host, imap_port, imap_security, smtp_host, smtp_port, smtp_security, sending, bot_ids, hint, created_at, updated_at`

func scanMailAccount(sc interface{ Scan(...any) error }) (domain.MailAccount, error) {
	var a domain.MailAccount
	var bots string
	var created, updated int64
	err := sc.Scan(&a.ID, &a.Address, &a.Name, &a.FromName, &a.User, &a.Auth, &a.IMAP.Host, &a.IMAP.Port, &a.IMAP.Security,
		&a.SMTP.Host, &a.SMTP.Port, &a.SMTP.Security, &a.Sending, &bots, &a.Hint, &created, &updated)
	if err != nil {
		return a, notFound(err)
	}
	a.BotIDs = []string{}
	a.CreatedAt, a.UpdatedAt = fromMs(created), fromMs(updated)
	return a, fromJSON(bots, &a.BotIDs)
}

// MailAccounts lists the mailboxes, the oldest first.
func (s *Store) MailAccounts(ctx context.Context) ([]domain.MailAccount, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+mailAccountCols+` FROM mail_accounts ORDER BY created_at, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.MailAccount{}
	for rows.Next() {
		a, err := scanMailAccount(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// MailAccount returns one mailbox.
func (s *Store) MailAccount(ctx context.Context, id string) (domain.MailAccount, error) {
	return scanMailAccount(s.db.QueryRowContext(ctx, `SELECT `+mailAccountCols+` FROM mail_accounts WHERE id = ?`, id))
}

// SaveMailAccount creates or changes a mailbox. secret nil keeps the stored
// password or token.
func (s *Store) SaveMailAccount(ctx context.Context, a domain.MailAccount, secret []byte) error {
	var sealed any
	if secret != nil {
		b, err := s.seal(secret)
		if err != nil {
			return err
		}
		sealed = b
	}
	if a.BotIDs == nil {
		a.BotIDs = []string{}
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO mail_accounts (`+mailAccountCols+`, sealed) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET address = excluded.address, name = excluded.name, from_name = excluded.from_name, user = excluded.user,
		auth = excluded.auth, imap_host = excluded.imap_host, imap_port = excluded.imap_port, imap_security = excluded.imap_security,
		smtp_host = excluded.smtp_host, smtp_port = excluded.smtp_port, smtp_security = excluded.smtp_security, sending = excluded.sending,
		bot_ids = excluded.bot_ids, hint = excluded.hint, updated_at = excluded.updated_at, sealed = coalesce(excluded.sealed, mail_accounts.sealed)`,
		a.ID, a.Address, a.Name, a.FromName, a.User, a.Auth, a.IMAP.Host, a.IMAP.Port, a.IMAP.Security, a.SMTP.Host, a.SMTP.Port, a.SMTP.Security,
		a.Sending, toJSON(a.BotIDs), a.Hint, ms(a.CreatedAt), ms(a.UpdatedAt), sealed)
	return err
}

// SaveMailSecret replaces only the password or token.
func (s *Store) SaveMailSecret(ctx context.Context, id string, secret []byte) error {
	b, err := s.seal(secret)
	if err != nil {
		return err
	}
	return checkAffected(s.db.ExecContext(ctx, `UPDATE mail_accounts SET sealed = ? WHERE id = ?`, b, id))
}

// MailSecret returns the password or token of a mailbox.
func (s *Store) MailSecret(ctx context.Context, id string) ([]byte, error) {
	var sealed []byte
	if err := s.db.QueryRowContext(ctx, `SELECT sealed FROM mail_accounts WHERE id = ?`, id).Scan(&sealed); err != nil {
		return nil, notFound(err)
	}
	return s.open(sealed)
}

// DeleteMailAccount forgets a mailbox and its password.
func (s *Store) DeleteMailAccount(ctx context.Context, id string) error {
	return checkAffected(s.db.ExecContext(ctx, `DELETE FROM mail_accounts WHERE id = ?`, id))
}

// --- outbox ---

const outgoingCols = `id, account_id, bot_id, message_id, ask_hash, sent_hash, recipients, subject, state, detail, created_at, updated_at`

// SaveOutgoingMail notes an attempt to send, or its result.
func (s *Store) SaveOutgoingMail(ctx context.Context, m domain.OutgoingMail) error {
	_, err := s.db.ExecContext(ctx, `INSERT OR REPLACE INTO mail_outbox (`+outgoingCols+`) VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`,
		m.ID, m.AccountID, m.BotID, m.MessageID, m.AskHash, m.SentHash, toJSON(m.Recipients), m.Subject, m.State, m.Detail, ms(m.CreatedAt), ms(m.UpdatedAt))
	return err
}

func (s *Store) outgoing(ctx context.Context, where string, args ...any) ([]domain.OutgoingMail, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+outgoingCols+` FROM mail_outbox WHERE `+where+` ORDER BY created_at DESC, id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.OutgoingMail
	for rows.Next() {
		var m domain.OutgoingMail
		var to string
		var created, updated int64
		if err := rows.Scan(&m.ID, &m.AccountID, &m.BotID, &m.MessageID, &m.AskHash, &m.SentHash, &to, &m.Subject, &m.State, &m.Detail, &created, &updated); err != nil {
			return nil, err
		}
		_ = fromJSON(to, &m.Recipients)
		m.CreatedAt, m.UpdatedAt = fromMs(created), fromMs(updated)
		out = append(out, m)
	}
	return out, rows.Err()
}

// SameOutgoingMail finds earlier attempts for the same mail since a time that
// did not fail, the newest first.
func (s *Store) SameOutgoingMail(ctx context.Context, accountID, hash string, since time.Time) ([]domain.OutgoingMail, error) {
	return s.outgoing(ctx, `account_id = ? AND (ask_hash = ? OR sent_hash = ?) AND created_at >= ? AND state <> 'failed'`, accountID, hash, hash, ms(since))
}

// OutgoingMailIn lists the attempts in a state.
func (s *Store) OutgoingMailIn(ctx context.Context, state string) ([]domain.OutgoingMail, error) {
	return s.outgoing(ctx, `state = ?`, state)
}

// PruneOutgoingMail forgets finished attempts from before a time.
func (s *Store) PruneOutgoingMail(ctx context.Context, before time.Time) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM mail_outbox WHERE created_at < ? AND state <> 'sending'`, ms(before))
	return err
}
