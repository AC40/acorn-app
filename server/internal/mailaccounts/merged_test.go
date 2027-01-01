package mailaccounts

import (
	"strings"
	"testing"

	"acorn/internal/approvals"
	"acorn/internal/mailbox/mailtest"
)

func TestOneToolSendsAndAnswersMail(t *testing.T) {
	d := newDesk(t)
	u, a := d.add("me@home.test", d.ada.ID)
	for _, s := range []string{"Plan", "Trip"} {
		u.Put("INBOX", "Message-Id: <"+s+"@x.test>\nFrom: Kim <kim@work.test>\nTo: me@home.test, Lee <lee@work.test>\nSubject: "+s+"\nDate: Tue, 22 Dec 2026 10:00:00 +0100\n\nWhat now?\n")
	}
	d.s.worker(a.ID).look()
	d.until("the mail", func() bool { return d.mails(a) == 2 })
	d.ok("mailbox_reply", map[string]any{"id": d.id("Plan"), "text": "Go.", "all": true, "reason": "Asked."})
	d.ok("mailbox_send", map[string]any{"answers": d.id("Trip"), "text": "Go.", "all": true, "reason": "Asked."})
	card := func(i int) (r approvals.Request) {
		r = d.cards()[i]
		r.Input = nil
		return r
	}
	old, now := card(0), card(1)
	if now.Tool != "mailbox_reply" || now.Class != old.Class || now.Kind != old.Kind || now.Title != old.Title || strings.ReplaceAll(now.Preview, "Trip", "Plan") != old.Preview || approvals.Summary(now) == "" {
		t.Errorf("the card is\n%+v\nand was\n%+v", now, old)
	}
	raw := string(d.mail.Got()[1].Raw)
	contains(t, raw, "In-Reply-To: <Trip@x.test>", "Subject: Re: Trip")
	d.no("mailbox_send", map[string]any{"answers": d.id("Trip"), "to": []string{"eve@evil.test"}, "text": "x"}, "to does not go with")
	d.no("mailbox_send", map[string]any{"answers": d.id("Trip"), "subject": "New", "text": "x"}, "subject does not go with")
	d.no("mailbox_send", map[string]any{"answers": "nope", "text": "x"}, "")
	d.no("mailbox_send", map[string]any{"to": []string{"kim@work.test"}, "subject": "x", "text": "x", "all": true}, "all does not go with")
	d.ok("mailbox_send", map[string]any{"answers": "", "all": false, "to": []string{"kim@work.test"}, "subject": "Fresh", "text": "x"})
	if n := len(d.mail.Got()); n != 3 || d.cards()[2].Tool != "mailbox_send" || strings.Contains(string(d.mail.Got()[2].Raw), "In-Reply-To") {
		t.Errorf("%d mails, the last card %+v", n, d.cards()[len(d.cards())-1])
	}
}

func TestOneToolReadsMailAndSavesAttachments(t *testing.T) {
	d := newDesk(t)
	u, a := d.add("me@home.test", d.ada.ID)
	u.Put("INBOX", "Message-Id: <f@x.test>\nFrom: kim@work.test\nTo: me@home.test\nSubject: Files\nMIME-Version: 1.0\nContent-Type: multipart/mixed; boundary=b\n\n"+
		"--b\nContent-Type: text/plain\n\nSee this.\n--b\nContent-Type: text/plain; name=\"list.txt\"\nContent-Disposition: attachment; filename=\"list.txt\"\n\neggs\n--b--\n")
	u.Put("INBOX", mailtest.Mail("2", "kim@work.test", "me@home.test", "Party", "open"))
	d.s.worker(a.ID).look()
	d.until("the mail", func() bool { return d.mails(a) == 2 })
	id := d.id("Files")
	without(t, d.ok("mailbox_read", map[string]any{"id": id, "attachment": 0}), "eggs")
	contains(t, d.ok("mailbox_read", map[string]any{"id": id, "attachment": 1}), "list.txt", "eggs")
	d.no("mailbox_read", map[string]any{"id": id, "attachment": 7}, "")
	contains(t, d.ok("mailbox_search", map[string]any{"accounts": true}), "me@home.test", `"role":"junk"`)
	contains(t, d.ok("mailbox_search", map[string]any{"accounts": false, "query": "open"}), "Party")
	without(t, d.ok("mailbox_search", map[string]any{"accounts": true, "limit": 5}), "Party")
	d.no("mailbox_search", map[string]any{"accounts": true, "query": "open"}, "query does not go with")
}
