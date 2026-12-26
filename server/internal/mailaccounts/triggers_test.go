package mailaccounts

import (
	"slices"
	"testing"
	"time"

	"acorn/internal/domain"
	"acorn/internal/mailbox"
	"acorn/internal/mailbox/mailtest"
)

// A trigger reads the folder at the server, the run that it starts reads the
// copy. The other folders are copied every few minutes only, so the mail that
// the user has just sent must get there with the trigger.
func TestTheRunFindsTheMailThatStartedIt(t *testing.T) {
	d := newDesk(t)
	u, a := d.add("me@home.test", d.ada.ID)
	d.ready(a)
	_, cur, err := d.s.NewMail(d.ctx, a.ID, "Sent", mailbox.Cursor{})
	if err != nil {
		t.Fatal(err)
	}
	u.Put("Sent", mailtest.Mail("list", "me@home.test", "kim@work.test", "The list", "Here is the list of the shrubs"))
	l, _, err := d.s.NewMail(d.ctx, a.ID, "Sent", cur)
	if err != nil || len(l) != 1 {
		t.Fatalf("%v %v", l, err)
	}
	if got, err := d.s.Since(d.ctx, d.ada.ID, time.Now().AddDate(-20, 0, 0), 50); err != nil || !slices.ContainsFunc(got, func(x domain.Letter) bool { return x.Sent && x.Subject == "The list" }) {
		t.Errorf("the copy does not have it: %+v", got)
	}
}
