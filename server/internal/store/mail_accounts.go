package store

import (
	"context"
	"database/sql"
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

func scanMailAccount(row scanner) (a domain.MailAccount, err error) {
	a.BotIDs = []string{}
	err = row.Scan(&a.ID, &a.Address, &a.Name, &a.FromName, &a.User, &a.Auth, &a.IMAP.Host, &a.IMAP.Port, &a.IMAP.Security,
		&a.SMTP.Host, &a.SMTP.Port, &a.SMTP.Security, &a.Sending, asJSON(&a.BotIDs), &a.Hint, asTime(&a.CreatedAt), asTime(&a.UpdatedAt))
	return a, rowErr("mail account", a.ID, err)
}

// MailAccounts lists the mailboxes, the oldest first.
func (s *Store) MailAccounts(ctx context.Context) ([]domain.MailAccount, error) {
	return list(ctx, s.db, scanMailAccount, `SELECT `+mailAccountCols+` FROM mail_accounts ORDER BY created_at, id`)
}

// MailAccount returns one mailbox.
func (s *Store) MailAccount(ctx context.Context, id string) (domain.MailAccount, error) {
	return scanMailAccount(s.db.QueryRowContext(ctx, `SELECT `+mailAccountCols+` FROM mail_accounts WHERE id = ?`, id))
}

// SaveMailAccount creates or changes a mailbox. secret nil keeps the stored
// password or token.
func (s *Store) SaveMailAccount(ctx context.Context, a domain.MailAccount, secret []byte) error {
	return s.saveMailAccount(ctx, s.db, a, secret)
}

// UpdateMailAccount changes a mailbox as it is stored at this moment, so that
// a slow change does not take back what somebody else changed in between. An
// error of change leaves it as it was.
func (s *Store) UpdateMailAccount(ctx context.Context, id string, secret []byte, change func(a *domain.MailAccount) error) (a domain.MailAccount, err error) {
	err = s.tx(ctx, func(tx *sql.Tx) error {
		if a, err = scanMailAccount(tx.QueryRowContext(ctx, `SELECT `+mailAccountCols+` FROM mail_accounts WHERE id = ?`, id)); err != nil {
			return err
		}
		if err := change(&a); err != nil {
			return err
		}
		return s.saveMailAccount(ctx, tx, a, secret)
	})
	return a, err
}

func (s *Store) saveMailAccount(ctx context.Context, q queryer, a domain.MailAccount, secret []byte) error {
	var sealed []byte
	if secret != nil {
		var err error
		if sealed, err = s.seal(secret); err != nil {
			return err
		}
	}
	_, err := q.ExecContext(ctx, `INSERT INTO mail_accounts (`+mailAccountCols+`, sealed) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET address = excluded.address, name = excluded.name, from_name = excluded.from_name, user = excluded.user,
		auth = excluded.auth, imap_host = excluded.imap_host, imap_port = excluded.imap_port, imap_security = excluded.imap_security,
		smtp_host = excluded.smtp_host, smtp_port = excluded.smtp_port, smtp_security = excluded.smtp_security, sending = excluded.sending,
		bot_ids = excluded.bot_ids, hint = excluded.hint, updated_at = excluded.updated_at, sealed = coalesce(excluded.sealed, mail_accounts.sealed)`,
		a.ID, a.Address, a.Name, a.FromName, a.User, a.Auth, a.IMAP.Host, a.IMAP.Port, a.IMAP.Security, a.SMTP.Host, a.SMTP.Port, a.SMTP.Security,
		a.Sending, jsonList(a.BotIDs), a.Hint, ms(a.CreatedAt), ms(a.UpdatedAt), sealed)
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
	return list(ctx, s.db, func(row scanner) (m domain.OutgoingMail, err error) {
		err = row.Scan(&m.ID, &m.AccountID, &m.BotID, &m.MessageID, &m.AskHash, &m.SentHash, asJSON(&m.Recipients), &m.Subject, &m.State, &m.Detail,
			asTime(&m.CreatedAt), asTime(&m.UpdatedAt))
		return m, rowErr("outgoing mail", m.ID, err)
	}, `SELECT `+outgoingCols+` FROM mail_outbox WHERE `+where+` ORDER BY created_at DESC, id`, args...)
}

// SameOutgoingMail finds earlier attempts for the same mail since a time that
// did not fail, the newest first.
func (s *Store) SameOutgoingMail(ctx context.Context, accountID, hash string, since time.Time) ([]domain.OutgoingMail, error) {
	return s.outgoing(ctx, `account_id = ? AND (ask_hash = ? OR sent_hash = ?) AND created_at >= ? AND state <> 'failed'`, accountID, hash, hash, ms(since))
}

// IsOutgoingMail reports whether Acorn sent a mail with this Message-ID.
func (s *Store) IsOutgoingMail(ctx context.Context, messageID string) (yes bool, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM mail_outbox WHERE message_id = ?)`, messageID).Scan(&yes)
	return yes, err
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
