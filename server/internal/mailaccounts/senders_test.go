package mailaccounts

import (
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
			if !look.Wrote(d.ctx, c.anna) {
				t.Fatal("the user wrote to Anna")
			}
			from := "Anna M. <" + c.eve + ">"
			if look.Wrote(d.ctx, c.eve) {
				t.Errorf("the user never wrote to %s", c.eve)
			}
			if look.Partner(d.ctx, from, "Anna Muster") {
				t.Errorf("%s counts as Anna Muster, and can close what the user promised her", c.eve)
			}
		})
	}
}
