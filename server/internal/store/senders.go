package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// MailSender is an address that wrote to the user, or that they wrote to.
type MailSender struct {
	Address, Name, NameKey string
	First                  time.Time
	Mails                  int
	Written                bool // the user wrote to it
}

const senderCols = `address, name, name_key, first_at, mails, written`

func scanSender(sc interface{ Scan(...any) error }) (m MailSender, err error) {
	var at int64
	err = sc.Scan(&m.Address, &m.Name, &m.NameKey, &at, &m.Mails, &m.Written)
	m.First = fromMs(at)
	return m, err
}

// MailSender returns what is known about an address.
func (s *Store) MailSender(ctx context.Context, address string) (MailSender, bool, error) {
	m, err := scanSender(s.db.QueryRowContext(ctx, `SELECT `+senderCols+` FROM mail_senders WHERE address = ?`, address))
	if errors.Is(err, sql.ErrNoRows) {
		return m, false, nil
	}
	return m, err == nil, err
}

// MailSendersNamed returns the addresses that use a name, the oldest first.
func (s *Store) MailSendersNamed(ctx context.Context, nameKey string) ([]MailSender, error) {
	return s.mailSenders(ctx, `name_key = ? AND name_key <> ''`, nameKey)
}

// MailSendersAt returns the addresses of a domain that were seen before a
// time, the oldest first.
func (s *Store) MailSendersAt(ctx context.Context, domain string, before time.Time) ([]MailSender, error) {
	return s.mailSenders(ctx, `substr(address, instr(address, '@') + 1) = ? AND first_at < ?`, domain, ms(before))
}

func (s *Store) mailSenders(ctx context.Context, where string, args ...any) ([]MailSender, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+senderCols+` FROM mail_senders WHERE `+where+` ORDER BY first_at LIMIT 10`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MailSender
	for rows.Next() {
		m, err := scanSender(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// SawMail counts a mail of a sender. key is the mail's: the same one counts
// once in a row, since several routines can see it.
func (s *Store) SawMail(ctx context.Context, m MailSender, key string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO mail_senders (address, name, name_key, first_at, mails, written, last_key) VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(address) DO UPDATE SET mails = mails + (last_key <> excluded.last_key) * excluded.mails, last_key = excluded.last_key,
			written = max(written, excluded.written), first_at = min(first_at, excluded.first_at),
			name = CASE WHEN name = '' THEN excluded.name ELSE name END, name_key = CASE WHEN name_key = '' THEN excluded.name_key ELSE name_key END`,
		m.Address, m.Name, m.NameKey, ms(m.First), m.Mails, boolInt(m.Written), key)
	return err
}
