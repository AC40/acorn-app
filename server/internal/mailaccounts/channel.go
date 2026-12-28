package mailaccounts

import (
	"context"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/emersion/go-imap"

	"acorn/internal/approvals"
	"acorn/internal/domain"
	"acorn/internal/mailbox"
)

func forChannel(err error) error {
	if errors.Is(err, errSignIn) {
		return mailbox.ErrSignIn
	}
	return err
}

func (s *Service) channelOp(ctx context.Context, id string, f func(c *mailbox.Conn) error) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	return forChannel(s.trigger(ctx, id, f))
}

func (s *Service) ChannelFolder(ctx context.Context, id, name string, create bool) (found string, err error) {
	name = strings.Trim(strings.TrimSpace(name), "/")
	err = s.channelOp(ctx, id, func(c *mailbox.Conn) error {
		fs, err := c.Folders()
		if err != nil {
			return err
		}
		if found = folderNamed(fs, name); found != "" {
			return nil
		}
		if !create {
			return fmt.Errorf("the mailbox has no folder %q", name)
		}
		l := make([]folderState, len(fs))
		for i, f := range fs {
			l[i].Folder = f
		}
		found = beside(l, name)
		if err := c.Create(found); err != nil {
			return fmt.Errorf("the folder %q could not be made: %w", name, err)
		}
		return nil
	})
	return found, err
}

func folderNamed(fs []mailbox.Folder, name string) string {
	for _, same := range []func(f mailbox.Folder) bool{
		func(f mailbox.Folder) bool { return f.Name == name },
		func(f mailbox.Folder) bool { return strings.EqualFold(f.Name, name) },
		func(f mailbox.Folder) bool { return f.Role == mailbox.RoleInbox && strings.EqualFold(name, "inbox") },
		func(f mailbox.Folder) bool {
			return f.Delim != "" && strings.EqualFold(path.Base(strings.ReplaceAll(f.Name, f.Delim, "/")), name)
		},
	} {
		if i := slices.IndexFunc(fs, same); i >= 0 {
			return fs[i].Name
		}
	}
	return ""
}

func (s *Service) ChannelNew(ctx context.Context, id, folder string, cur mailbox.Cursor) (out []mailbox.Message, next mailbox.Cursor, err error) {
	next = cur
	err = s.channelOp(ctx, id, func(c *mailbox.Conn) error {
		var failed []uint32
		out, failed, next, err = c.NewMessages(folder, cur, s.Now())
		if len(failed) > 0 {
			s.Log.Warn("mail: the server could not hand over new mail, so the channel does not get it", "account", id, "mails", len(failed))
		}
		return err
	})
	return out, next, err
}

func (s *Service) ChannelFile(ctx context.Context, id, folder string, validity, uid uint32, f mailbox.File, limit int) (data []byte, err error) {
	err = s.channelOp(ctx, id, func(c *mailbox.Conn) error {
		st, err := c.Open(folder, false)
		if err != nil {
			return err
		}
		if st.Validity != validity {
			return ErrMoved
		}
		data, err = c.File(uid, f, limit)
		return err
	})
	return data, err
}

func (s *Service) ChannelMove(ctx context.Context, id, folder string, validity, uid uint32, to string) error {
	return s.channelOp(ctx, id, func(c *mailbox.Conn) error {
		st, err := c.Open(folder, true)
		if err != nil {
			return err
		}
		if st.Validity != validity {
			return ErrMoved
		}
		if err := c.Move([]uint32{uid}, to); !errors.Is(err, mailbox.ErrLeftBehind) {
			return err
		}
		return nil
	})
}

func (s *Service) WroteThis(ctx context.Context, m mailbox.Message) bool {
	if len(m.From) != 1 || m.MessageID == "" || m.Forged {
		return false
	}
	all, err := s.Store.MailAccounts(ctx)
	if err != nil {
		return false
	}
	i := slices.IndexFunc(all, func(a domain.MailAccount) bool { return strings.EqualFold(a.Address, mailbox.AddressOf(m.From[0])) })
	if i < 0 {
		return false
	}
	var waits []time.Duration
	if s.Now().Sub(m.At) < time.Minute {
		waits = []time.Duration{5 * time.Second}
	}
	same := false
	s.inSent(ctx, all[i].ID, m.MessageID, waits, func(c *mailbox.Conn, uid uint32) error {
		l, _, err := c.Messages([]uint32{uid})
		same = err == nil && len(l) == 1 && sameWords(l[0], m)
		return err
	})
	return same
}

func sameWords(a, b mailbox.Message) bool {
	words := func(m mailbox.Message) string { return strings.Join(strings.Fields(m.Text), " ") }
	return a.Subject == b.Subject && a.Date.Equal(b.Date) && !a.Cut && !b.Cut && words(a) == words(b) && len(a.Files) == len(b.Files)
}

type ChannelAnswer struct {
	MessageID string
	Folders   []string
}

type ChannelLetter struct {
	letter letter
	to     *ChannelAnswer
	begin  time.Time
}

func (l ChannelLetter) Mail() approvals.Email { return l.letter.mail }

func (l ChannelLetter) Notes() []domain.ApprovalWarning { return l.letter.notes }

func (s *Service) ChannelLetter(ctx context.Context, id string, m approvals.Email, to *ChannelAnswer) (ChannelLetter, error) {
	a, err := s.Store.MailAccount(ctx, id)
	if err != nil {
		return ChannelLetter{}, forTrigger(err)
	}
	if err := cannotSend(a); err != nil {
		return ChannelLetter{}, err
	}
	l := ChannelLetter{letter: letter{account: a, mail: m}, to: to, begin: s.Now()}
	if to != nil && to.MessageID != "" {
		l.letter.answers = &storedMail{MessageID: to.MessageID}
	}
	old, was, err := s.ready(ctx, &l.letter, l.begin)
	switch {
	case err != nil:
		return ChannelLetter{}, err
	case was && old.State == domain.MailSendingNow:
		return ChannelLetter{}, errorf("%s Nothing was sent now.", s.beforeText(ctx, old))
	case was:
		l.letter.notes = append(l.letter.notes, s.secondTime(ctx, old))
	}
	return l, nil
}

func (s *Service) ChannelSend(ctx context.Context, botID string, l ChannelLetter, m approvals.Email, asked bool) (string, error) {
	id := l.letter.account.ID
	a, err := s.Store.MailAccount(ctx, id)
	if err != nil {
		return "", forTrigger(err)
	}
	if err := cannotSend(a); err != nil {
		return "", err
	}
	if err := checkMail(m); err != nil {
		return "", errorf("Nothing was sent. %s", err)
	}
	ctx = context.WithoutCancel(ctx)
	l.letter.again = asked && len(l.letter.notes) > 0
	folder, uid := "", uint32(0)
	if l.letter.answers != nil {
		folder, uid = s.readAnswered(ctx, id, l)
	}
	text, err := s.sendAllowed(ctx, botID, a, l.letter, m, l.begin)
	if err == nil && uid != 0 {
		if err := s.markAnswered(ctx, id, folder, uid, l.to.MessageID); err != nil {
			s.Log.Warn("mail: the mark for an answered mail was not set", "account", id, "err", kindForLog(err))
		}
	}
	return text, err
}

func (s *Service) readAnswered(ctx context.Context, id string, l ChannelLetter) (folder string, uid uint32) {
	err := s.channelOp(ctx, id, func(c *mailbox.Conn) error {
		fs, err := c.Folders()
		if err != nil {
			return err
		}
		for _, name := range l.to.Folders {
			f := folderNamed(fs, strings.Trim(name, "/"))
			if f == "" {
				continue
			}
			u, err := findIn(c, f, l.to.MessageID)
			if err != nil {
				return err
			}
			if u == 0 {
				continue
			}
			ms, _, err := c.Messages([]uint32{u})
			if err == nil && len(ms) == 1 {
				folder, uid = f, u
				l.letter.answers.InReplyTo, l.letter.answers.Refs = ms[0].InReplyTo, ms[0].Refs
			}
			return err
		}
		return nil
	})
	if err != nil {
		s.Log.Warn("mail: the answered mail was not read", "account", id, "err", kindForLog(err))
	}
	return folder, uid
}

func (s *Service) markAnswered(ctx context.Context, id, folder string, uid uint32, messageID string) error {
	return s.channelOp(ctx, id, func(c *mailbox.Conn) error {
		if u, err := findIn(c, folder, messageID); err != nil || u != uid {
			return err
		}
		if _, err := c.Open(folder, true); err != nil {
			return err
		}
		return c.SetFlag([]uint32{uid}, imap.AnsweredFlag, true)
	})
}
