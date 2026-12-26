package appsources

import (
	"context"
	"testing"
	"time"

	"acorn/internal/appevents"
	"acorn/internal/domain"
	"acorn/internal/mailbox"
)

type inbox struct {
	Mail // the rest is not asked
	list []appevents.Mail
	cur  mailbox.Cursor
}

func (b inbox) NewMail(context.Context, string, string, mailbox.Cursor) ([]appevents.Mail, mailbox.Cursor, error) {
	return b.list, b.cur, nil
}

// The date in a mail is what its sender wrote: an old one is new mail all the
// same, and the event shows it.
func TestNewMailWithAnOldDate(t *testing.T) {
	t.Parallel()
	old, now := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC), time.Date(2026, 5, 4, 12, 0, 0, 0, time.UTC)
	s := &Service{Now: func() time.Time { return now }}
	s.Mail = inbox{list: []appevents.Mail{{ID: "1", From: "a@x.test", At: old}, {ID: "2", From: "b@x.test", At: now}}, cur: mailbox.Cursor{LastUID: 7, More: true}}
	c := domain.EventConfig{Source: appevents.Email, AccountID: "a", Events: []string{"message.received"}}
	r, err := s.Read(context.Background(), "", c, nil)
	if err != nil {
		t.Fatal(err)
	}
	if r.Next != 10*time.Second {
		t.Errorf("there is more, but the next check comes in %v", r.Next)
	}
	got, mem := r.Take(nil, now)
	if len(got) != 2 || !got[0].At.Equal(old) || !got[1].At.Equal(now) {
		t.Fatalf("%+v", got)
	}
	if got, _ = r.Take(mem, now); len(got) != 0 {
		t.Errorf("a second time: %+v", got)
	}
}
