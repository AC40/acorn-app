package mailaccounts

import (
	"context"
	"fmt"
	"net/mail"
	"slices"
	"strings"
	"time"

	"acorn/internal/domain"
	"acorn/internal/mailbox"
)

// Met says what the copied mail knows about an address (package senders).
func (s *Service) Met(ctx context.Context, address string, before time.Time) (n int, first time.Time, written bool) {
	// The database finds a piece of text. "muster@x" is one of "anna.muster@x".
	err := s.each(ctx, `SELECT m.sender, m.at FROM mails m WHERE `+names("sender")+` AND m.at < ? ORDER BY m.at`, address, before, func(l string, at int64) bool {
		if holdsAddress(l, address) {
			if n++; n == 1 {
				first = fromUnix(at)
			}
		}
		return true
	})
	for _, column := range []string{"recipients", "cc"} {
		if err != nil {
			break
		}
		err = s.each(ctx, `SELECT m.`+column+`, m.at FROM mails m JOIN places p ON p.n = m.n JOIN folders f ON f.account = p.account AND f.name = p.folder
			WHERE f.role = 'sent' AND `+names(column)+` AND m.at < ?`, address, before, func(l string, _ int64) bool {
			written = written || holdsAddress(l, address)
			return !written
		})
	}
	if err != nil {
		s.Log.Error("mail: look for an address", "err", err)
		return 0, time.Time{}, false
	}
	return n, first, written
}

// each runs a query for a piece of text before a time and hands on the rows,
// until f has enough.
func (s *Service) each(ctx context.Context, query, text string, before time.Time, f func(people string, at int64) bool) error {
	rows, err := s.copy.db.QueryContext(ctx, query, like(text), unix(before))
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var l string
		var at int64
		if err := rows.Scan(&l, &at); err != nil {
			return err
		}
		if !f(l, at) {
			break
		}
	}
	return rows.Err()
}

// holdsAddress reports whether one of the people in a list has this address.
func holdsAddress(people, address string) bool {
	return slices.ContainsFunc(list(people), func(p string) bool {
		if a, err := mail.ParseAddress(p); err == nil {
			p = a.Address
		} else if i := strings.LastIndex(p, "<"); i >= 0 {
			p = strings.TrimSuffix(strings.TrimSpace(p[i+1:]), ">")
		}
		return strings.EqualFold(strings.TrimSpace(p), strings.TrimSpace(address))
	})
}

// Named returns the addresses that used a name in the copied mail.
func (s *Service) Named(ctx context.Context, name string, before time.Time) (out []string) {
	err := s.each(ctx, `SELECT DISTINCT m.sender, 0 FROM mails m WHERE `+names("sender")+` AND m.at < ? LIMIT 20`, name, before, func(l string, _ int64) bool {
		for _, p := range list(l) {
			if a, err := mail.ParseAddress(p); err == nil && !slices.Contains(out, strings.ToLower(a.Address)) {
				out = append(out, strings.ToLower(a.Address))
			}
		}
		return true
	})
	if err != nil {
		s.Log.Error("mail: look for a name", "err", err)
	}
	return out
}

// SentFolder names the folder with the sent mail of an account ("" = none).
func (s *Service) SentFolder(ctx context.Context, id string) (name string, err error) {
	err = s.with(ctx, id, func(c *mailbox.Conn) error {
		n, ok, err := roleFolder(c, mailbox.RoleSent)
		if ok {
			name = n
		}
		return err
	})
	return name, err
}

// HoldsSent reports whether a folder is the one with the user's sent mail.
func (s *Service) HoldsSent(ctx context.Context, account, folder string) (yes bool) {
	if folder == "" {
		return false
	}
	_ = s.copy.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM folders WHERE account = ? AND name = ? AND role = ?)`, account, folder, mailbox.RoleSent).Scan(&yes)
	return yes
}

// hidden returns a function that takes out of a mail what the bot was told to
// forget. The mail itself stays as it is, for the user.
func (s *Service) hidden(ctx context.Context, botID string) (func(m *storedMail), error) {
	clean, err := s.Hidden(ctx, botID)
	return func(m *storedMail) { m.Subject, m.Text = clean(m.At, m.Subject), clean(m.At, m.Text) }, err
}

// Since returns the mail that came and went after a time, in the accounts of
// a bot, the oldest first; with more than limit the newest ones. Spam, drafts
// and the bin are left out.
func (s *Service) Since(ctx context.Context, botID string, since time.Time, limit int) ([]domain.Letter, error) {
	accounts, err := s.ForBot(ctx, botID)
	if err != nil || len(accounts) == 0 {
		return nil, err
	}
	l, err := s.copy.query(ctx, `SELECT `+mailCols+` FROM mails m WHERE m.account IN (SELECT value FROM json_each(?)) AND m.at >= ?
		AND `+cameOrWent+` ORDER BY m.at DESC, m.n DESC LIMIT ?`, js(ids(accounts)), unix(since), limit)
	if err != nil {
		return nil, err
	}
	hide, err := s.hidden(ctx, botID)
	if err != nil {
		return nil, err
	}
	slices.Reverse(l)
	out := make([]domain.Letter, 0, len(l))
	for _, m := range l {
		hide(&m)
		x := domain.Letter{ID: m.ID, From: strings.Join(m.From, ", "), To: strings.Join(append(m.To, m.Cc...), ", "), Subject: m.Subject, Text: m.Text, At: m.At, Forged: m.Forged}
		x.Sent = slices.ContainsFunc(m.Places, func(p place) bool { return p.Role == mailbox.RoleSent })
		if n := len(m.Files); n > 0 {
			x.Text += fmt.Sprintf(" (%d attachments)", n)
		}
		out = append(out, x)
	}
	return out, nil
}
