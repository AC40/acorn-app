package store

import (
	"context"
	"errors"
	"time"
)

type MailSender struct {
	Address, Name, NameKey string
	First                  time.Time
	Mails                  int
	Written                bool
}

const senderCols = `address, name, name_key, first_at, mails, written`

func scanSender(row scanner) (m MailSender, err error) {
	err = row.Scan(&m.Address, &m.Name, &m.NameKey, asTime(&m.First), &m.Mails, &m.Written)
	return m, rowErr("mail sender", m.Address, err)
}

func (s *Store) MailSender(ctx context.Context, address string) (MailSender, bool, error) {
	m, err := scanSender(s.db.QueryRowContext(ctx, `SELECT `+senderCols+` FROM mail_senders WHERE address = ?`, address))
	if errors.Is(err, ErrNotFound) {
		return m, false, nil
	}
	return m, err == nil, err
}

func (s *Store) MailSendersNamed(ctx context.Context, nameKey string) ([]MailSender, error) {
	return s.mailSenders(ctx, `name_key = ? AND name_key <> ''`, nameKey)
}

func (s *Store) MailSendersAt(ctx context.Context, domain string, before time.Time) ([]MailSender, error) {
	return s.mailSenders(ctx, `substr(address, instr(address, '@') + 1) = ? AND first_at < ?`, domain, ms(before))
}

func (s *Store) mailSenders(ctx context.Context, where string, args ...any) ([]MailSender, error) {
	return list(ctx, s.db, scanSender, `SELECT `+senderCols+` FROM mail_senders WHERE `+where+` ORDER BY first_at LIMIT 10`, args...)
}

func (s *Store) SawMail(ctx context.Context, m MailSender, key string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO mail_senders (address, name, name_key, first_at, mails, written, last_key) VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(address) DO UPDATE SET mails = mails + (last_key <> excluded.last_key) * excluded.mails, last_key = excluded.last_key,
			written = max(written, excluded.written), first_at = min(first_at, excluded.first_at),
			name = CASE WHEN name = '' THEN excluded.name ELSE name END, name_key = CASE WHEN name_key = '' THEN excluded.name_key ELSE name_key END`,
		m.Address, m.Name, m.NameKey, ms(m.First), m.Mails, m.Written, key)
	return err
}
