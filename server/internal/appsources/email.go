package appsources

import (
	"cmp"
	"context"
	"strings"
	"time"

	"acorn/internal/appevents"
	"acorn/internal/domain"
)

type email struct{ *Service }

func (e email) check(c domain.EventConfig, keep *domain.EventConfig) error {
	if keep.AccountID == "" {
		return invalid("connect a mailbox first")
	}
	keep.Folder = cmp.Or(strings.TrimSpace(c.Folder), "INBOX")
	return nil
}

func (e email) read(ctx context.Context, _ string, c domain.EventConfig, old *memory, _ time.Time) (takeFunc, time.Duration, error) {
	mails, cur, err := e.Mail.NewMail(ctx, c.AccountID, cmp.Or(c.Folder, "INBOX"), old.Mail)
	if err != nil {
		return nil, 0, err
	}
	var next time.Duration
	if cur.More {
		next = 10 * time.Second
	}
	return func(m *memory, now time.Time) []appevents.Event {
		l := m.list("")
		if l.Since.IsZero() { // the cursor already leaves out old mail
			l.Since = now
		}
		// The date in a mail can be anything: it must not decide what is old.
		dates := map[string]time.Time{}
		var list []appevents.Event
		for _, x := range mails {
			ev := x.Event()
			dates[ev.Key], ev.At = ev.At, time.Time{}
			list = append(list, ev)
		}
		m.Mail = cur
		out := l.Take(list, now)
		for i := range out {
			out[i].At = dates[out[i].Key]
		}
		return out
	}, next, nil
}

func (e email) sample(ctx context.Context, _ string, c domain.EventConfig, _ time.Time) ([]appevents.Event, string, error) {
	mails, err := e.Mail.RecentMail(ctx, c.AccountID, cmp.Or(c.Folder, "INBOX"), 30)
	var list []appevents.Event
	for _, m := range mails {
		list = append(list, m.Event())
	}
	return newestFirst(list), "the newest 30 mails", err
}
