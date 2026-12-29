package mailaccounts

import (
	"strings"
	"testing"
	"time"

	"acorn/internal/mailbox/mailtest"
	people "acorn/internal/senders"
)

func TestPartOfAnAddressIsNotTheAddress(t *testing.T) {
	for name, c := range map[string]struct{ anna, eve string }{
		"the end of the name, at a free provider": {"anna.muster@gmail.com", "muster@gmail.com"},
		"the beginning of the domain":             {"anna@muster.com", "anna@muster.co"},
	} {
		t.Run(name, func(t *testing.T) {
			d := newDesk(t)
			u := d.mail.User("me@home.test", "pw")
			u.PutAt("Sent", mailtest.Mail("a", "me@home.test", "Anna Muster <"+c.anna+">", "Hello", "Hello Anna"), time.Now().AddDate(0, 0, -9))
			d.ready(d.connect("me@home.test", d.ada.ID))
			look := people.New(d.st, d.s)
			line := func(address string) string {
				return look.Look(d.ctx, people.Mail{Key: address, From: "Anna Muster <" + address + ">", At: time.Now()})
			}
			if got := line(c.anna); strings.Contains(got, "WARNING") {
				t.Fatalf("the user wrote to Anna: %s", got)
			}
			if got := line(c.eve); !strings.Contains(got, "WARNING: "+c.eve) {
				t.Errorf("%s is not Anna, but nothing warns of it: %s", c.eve, got)
			}
		})
	}
}
