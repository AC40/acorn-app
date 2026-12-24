package mailaccounts

import (
	"context"
	"time"

	"github.com/emersion/go-imap"

	"acorn/internal/appevents"
	"acorn/internal/domain"
	"acorn/internal/mailbox"
)

// box is an open mailbox. The rest of this package reads mail only through
// it, so that another way in (Microsoft Graph, for organizations that do not
// allow IMAP) needs a second implementation and nothing else. Search takes
// the criteria of IMAP; they are plain data.
type box interface {
	Folders() ([]mailbox.Folder, error)
	Create(folder string) error
	Open(folder string, write bool) (mailbox.Status, error)
	Current() string
	Writable() bool
	Flags(from uint32) (map[uint32][]string, error)
	Search(*imap.SearchCriteria) ([]uint32, error)
	Messages(uids []uint32) (out []mailbox.Message, failed []uint32, err error)
	File(uid uint32, f mailbox.File, limit int) ([]byte, error)
	Append(folder string, flags []string, at time.Time, raw []byte) (uint32, error)
	SetFlag(uids []uint32, flag string, on bool) error
	Move(uids []uint32, dst string) error
	New(folder string, cur mailbox.Cursor, now time.Time) ([]appevents.Mail, mailbox.Cursor, error)
	Recent(folder string, n int) ([]appevents.Mail, error)
	Idle(stop <-chan struct{}) error
	Close()
}

// transport opens mailboxes and sends. Its errors are those of package
// mailbox: ErrSignIn, ErrSwitchedOff, ErrUnreachable, ErrBusy, ErrMaybeSent.
type transport interface {
	Open(ctx context.Context, a mailbox.Account) (box, error)
	// CheckSending signs in for sending and sends nothing.
	CheckSending(ctx context.Context, a mailbox.Account) error
	Send(ctx context.Context, a mailbox.Account, from string, to []string, raw []byte) error
}

// transportOf is the way to the mail of an account: the same for all so far.
func transportOf(domain.MailAccount) transport { return imapSMTP{} }

type imapSMTP struct{}

func (imapSMTP) Open(ctx context.Context, a mailbox.Account) (box, error) {
	c, err := mailbox.Dial(ctx, a)
	if err != nil {
		return nil, err // not a box that holds a nil *Conn
	}
	return c, nil
}

func (imapSMTP) CheckSending(ctx context.Context, a mailbox.Account) error {
	return mailbox.CheckSMTP(ctx, a)
}

func (imapSMTP) Send(ctx context.Context, a mailbox.Account, from string, to []string, raw []byte) error {
	return mailbox.Send(ctx, a, from, to, raw)
}
