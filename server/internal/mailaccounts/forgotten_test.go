package mailaccounts

import (
	"context"
	"strings"
	"testing"
	"time"
)

// The mail stays as it is, but the bot does not find in it what it was told
// to forget.
func TestForgottenWordsInMail(t *testing.T) {
	d := newDesk(t)
	u, a := d.add("me@home.test", d.ada.ID)
	u.Put("INBOX", "Message-Id: <c@x.test>\nFrom: Kim <kim@work.test>\nTo: me@home.test\nSubject: Door 5093\n\nThe code is 5093, see you on Monday.\n")
	d.s.worker(a.ID).look()
	d.until("the mail", func() bool { return d.mails(a) == 1 })
	id := d.id("Door 5093")
	d.s.Hidden = func(context.Context, string) (func(time.Time, string) string, error) {
		return func(_ time.Time, s string) string { return strings.ReplaceAll(s, "5093", "[forgotten]") }, nil
	}
	for _, out := range []string{text(d.callAs(d.ada, "mailbox_search", map[string]any{"query": "Monday"})), text(d.callAs(d.ada, "mailbox_read", map[string]any{"id": id}))} {
		without(t, out, "5093")
		if !strings.Contains(out, "[forgotten]") || !strings.Contains(out, "Monday") {
			t.Fatal(out)
		}
	}
	letters, err := d.s.Since(context.Background(), d.ada.ID, time.Unix(0, 0), 5)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range letters {
		without(t, l.Subject+l.Text, "5093")
	}
}
