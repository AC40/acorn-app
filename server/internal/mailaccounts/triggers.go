package mailaccounts

import (
	"context"
	"errors"
	"fmt"

	"acorn/internal/appevents"
	"acorn/internal/mailbox"
	"acorn/internal/store"
)

// What the event triggers need (package appsources). They use the same
// accounts and the same connection as the tools of the bots.

// forTrigger makes an error that a trigger understands. A mailbox that needs
// a new password does not pause its triggers: the user hears about it once,
// and everything goes on when it is entered.
func forTrigger(err error) error {
	if errors.Is(err, errGone) || errors.Is(err, store.ErrNotFound) {
		return fmt.Errorf("%w: %w", errGone, appevents.ErrSignIn)
	}
	return err
}

func (s *Service) trigger(ctx context.Context, id string, f func(c *mailbox.Conn) error) error {
	if _, err := s.Store.MailAccount(ctx, id); err != nil {
		return forTrigger(err)
	}
	err := s.with(ctx, id, f)
	if errors.Is(err, errGone) {
		if _, gone := s.Store.MailAccount(ctx, id); gone == nil {
			return errors.New("the mail account is being set up again; Acorn tries again soon")
		}
	}
	return forTrigger(err)
}

// NewMail returns the mails of a folder that came after the cursor. They are
// in the copy before anybody hears of them: the run that a mail starts looks
// there who wrote it, and to whom the user wrote.
func (s *Service) NewMail(ctx context.Context, id, folder string, cur mailbox.Cursor) (out []appevents.Mail, next mailbox.Cursor, err error) {
	next = cur
	err = s.trigger(ctx, id, func(c *mailbox.Conn) error {
		var failed []uint32
		out, failed, next, err = c.New(folder, cur, s.Now())
		if len(failed) > 0 {
			s.Log.Warn("mail: the server could not hand over new mail, so no routine hears of it", "account", id, "mails", len(failed))
		}
		if w := s.worker(id); err == nil && len(out) > 0 && w != nil {
			err = w.catchUp(c, folder)
		}
		return err
	})
	return out, next, err
}

// RecentMail returns the newest mails of a folder, the newest first.
func (s *Service) RecentMail(ctx context.Context, id, folder string, n int) (out []appevents.Mail, err error) {
	err = s.trigger(ctx, id, func(c *mailbox.Conn) error {
		out, err = c.Recent(folder, n)
		return err
	})
	return out, err
}

// MailFolders lists the folders of an account.
func (s *Service) MailFolders(ctx context.Context, id string) (out []string, err error) {
	err = s.trigger(ctx, id, func(c *mailbox.Conn) error {
		l, err := c.Folders()
		for _, f := range l {
			out = append(out, f.Name)
		}
		return err
	})
	return out, err
}
