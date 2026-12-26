package mailaccounts

import (
	"fmt"
	"testing"
	"time"

	"acorn/internal/mailbox/mailtest"
)

func TestMailInTheBinIsNotFound(t *testing.T) {
	d := newDesk(t)
	u, a := d.add("me@home.test", d.ada.ID)
	u.Put("INBOX", mailtest.Mail("1", "kim@work.test", "me@home.test", "Offer", "about the boat"))
	u.Put("INBOX", mailtest.Mail("2", "kim@work.test", "me@home.test", "Prize", "about the boat"))
	d.s.worker(a.ID).look()
	d.until("the mails", func() bool { return d.mails(a) == 2 })
	offer := d.id("Offer")
	d.ok("mailbox_move", map[string]any{"ids": []string{offer}, "to": "trash"})
	d.ok("mailbox_move", map[string]any{"ids": []string{d.id("Prize")}, "to": "junk"})
	contains(t, d.ok("mailbox_search", map[string]any{"query": "boat"}), `"found": 0`)
	contains(t, d.ok("mailbox_search", map[string]any{"query": "boat", "folder": "trash"}), "Offer")

	// Back from the bin it is mail like any other.
	d.ok("mailbox_move", map[string]any{"ids": []string{offer}, "to": "inbox"})
	contains(t, d.ok("mailbox_search", map[string]any{"query": "boat"}), "Offer")
	d.ok("mailbox_move", map[string]any{"ids": []string{offer}, "to": "trash"})

	// After a week the copy forgets what is only in the bin.
	now := d.s.Now()
	if err := d.s.copy.clean(d.ctx, a.ID, now); err != nil {
		t.Fatal(err)
	}
	if d.mails(a) != 2 {
		t.Fatal("the ids must still work for the way back")
	}
	if err := d.s.copy.clean(d.ctx, a.ID, now.AddDate(0, 0, 8)); err != nil {
		t.Fatal(err)
	}
	if n := d.mails(a); n != 0 {
		t.Fatalf("%d mails are kept for ever", n)
	}
}

func TestSearchForPeople(t *testing.T) {
	d := newDesk(t)
	u, a := d.add("me@home.test", d.ada.ID)
	u.Put("INBOX", mailtest.Mail("1", `"Smith & Co" <kim@work.test>`, `me@home.test, "Lee ""The Boat"" Ray" <lee@work.test>`, "Offer", "x"))
	d.s.worker(a.ID).look()
	d.until("the mail", func() bool { return d.mails(a) == 1 })
	for _, x := range []map[string]any{{"from": "Smith & Co"}, {"from": "Co <kim@work.test>"}, {"from": "KIM@"}, {"to": "Ray <lee@"}} {
		contains(t, d.ok("mailbox_search", x), `"found": 1`)
	}
	for _, x := range []map[string]any{{"from": "u003c"}, {"from": "lee@"}, {"to": "kim@"}, {"from": "k_m@"}} {
		contains(t, d.ok("mailbox_search", x), `"found": 0`)
	}
	if l := d.s.Named(d.ctx, "Smith & Co", time.Now().Add(time.Hour)); len(l) != 1 || l[0] != "kim@work.test" {
		t.Fatal(l)
	}
}

// The newest hits on the server must not hide the ones with an attachment.
func TestOlderMailWithAttachmentOrCc(t *testing.T) {
	d := newDesk(t)
	u, a := d.add("me@home.test", d.ada.ID)
	old := d.s.Now().AddDate(-2, 0, 0)
	u.PutAt("INBOX", "Message-Id: <f@x.test>\nFrom: kim@work.test\nTo: me@home.test\nSubject: Contract\nMIME-Version: 1.0\nContent-Type: multipart/mixed; boundary=b\n\n"+
		"--b\nContent-Type: text/plain\n\nSee this.\n--b\nContent-Type: application/pdf; name=a.pdf\nContent-Disposition: attachment; filename=a.pdf\n\nx\n--b--\n", old)
	u.PutAt("INBOX", "Message-Id: <c@x.test>\nFrom: kim@work.test\nTo: me@home.test\nCc: Lee <lee@work.test>\nSubject: For Lee too\n\nx\n", old)
	for i := range 30 {
		u.PutAt("INBOX", mailtest.Mail(fmt.Sprint("n", i), "kim@work.test", "me@home.test", fmt.Sprint("Plain ", i), "x"), old.AddDate(0, 0, 1))
	}
	d.ready(a)
	// The search for attachments comes last: it reads all these mails.
	contains(t, d.ok("mailbox_search", map[string]any{"to": "lee@work.test", "older": true}), "For Lee too")
	contains(t, d.ok("mailbox_search", map[string]any{"attachments": true, "older": true}), "Contract")
}
