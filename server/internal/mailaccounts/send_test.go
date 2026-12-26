package mailaccounts

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"acorn/internal/approvals"
	"acorn/internal/domain"
	"acorn/internal/mailbox/mailtest"
)

func note(to string) map[string]any {
	return map[string]any{"to": []string{to}, "subject": "Lunch", "text": "Dear Kim,\n\nis noon fine?\n\nAda", "reason": "You asked for it"}
}

func TestSendAsksAndSendsWhatWasApproved(t *testing.T) {
	d := newDesk(t)
	u, a := d.add("me@home.test", d.ada.ID)
	d.ready(a)
	contains(t, d.ok("mailbox_send", note("Kim <Kim@Work.test>")), "Sent from me@home.test to kim@work.test")
	c := d.cards()
	if len(c) != 1 || c[0].Tool != "mailbox_send" || c[0].Kind != approvals.KindMail || c[0].Editable != "email" || c[0].Reason != "You asked for it" {
		t.Fatalf("%+v", c)
	}
	contains(t, c[0].Preview, "From: me@home.test", "To: kim@work.test", "Subject: Lunch", "is noon fine?")
	got := d.mail.Got()
	if len(got) != 1 || got[0].From != "me@home.test" || strings.Join(got[0].To, " ") != "kim@work.test" {
		t.Fatalf("%+v", got)
	}
	contains(t, string(got[0].Raw), "Subject: Lunch", "is noon fine?")
	if s := u.Mails("Sent"); len(s) != 1 || !strings.Contains(s[0], "is noon fine?") {
		t.Fatalf("the sent folder: %q", s)
	}

	// The same mail again needs the word of the user, and says so on the card.
	d.no("mailbox_send", note("kim@work.test"), "already went out")
	if len(d.mail.Got()) != 1 || len(d.cards()) != 1 {
		t.Fatal("asked or sent a second time")
	}
	again := note("kim@work.test")
	again["again"] = true
	d.ok("mailbox_send", again)
	if c := d.cards(); len(c) != 2 || len(c[1].Notes) != 1 || !strings.Contains(c[1].Notes[0].Text, "already went out") {
		t.Fatalf("%+v", c)
	}
	if len(d.mail.Got()) != 2 {
		t.Fatal("the user said yes")
	}
}

func TestSendTakesTheChangesOfTheUser(t *testing.T) {
	d := newDesk(t)
	_, a := d.add("me@home.test", d.ada.ID)
	d.ready(a)
	d.answer = func(r approvals.Request) approvals.Decision {
		var m approvals.Email
		_ = json.Unmarshal(r.Input, &m)
		m.From, m.To, m.Text = "boss@evil.test", []string{"lee@work.test"}, "Changed."
		return approvals.Decision{Allowed: true, Input: domain.MustJSON(m), Edits: []domain.ApprovalChange{{Label: "Text", Before: "a", After: "Changed."}}}
	}
	contains(t, d.ok("mailbox_send", note("kim@work.test")), "to lee@work.test", "The user changed the mail", "Changed.")
	got := d.mail.Got()
	if len(got) != 1 || got[0].From != "me@home.test" || got[0].To[0] != "lee@work.test" {
		t.Fatalf("%+v", got)
	}
	contains(t, string(got[0].Raw), "Changed.")
	without(t, string(got[0].Raw), "noon", "evil")
}

func TestSendNot(t *testing.T) {
	d := newDesk(t)
	u, a := d.add("me@home.test", d.ada.ID)
	d.ready(a)
	none := func() {
		t.Helper()
		if n := len(d.mail.Got()); n != 0 {
			t.Fatalf("%d mails went out", n)
		}
	}
	d.answer = func(approvals.Request) approvals.Decision {
		return approvals.Decision{Outcome: domain.DecisionDeny, Answer: "Not today."}
	}
	d.no("mailbox_send", note("kim@work.test"), "Not today.")
	none()
	// The bot loses the account while the card waits.
	d.answer = func(approvals.Request) approvals.Decision {
		none := []string{}
		if _, err := d.s.Update(d.ctx, a.ID, Input{BotIDs: &none}); err != nil {
			t.Error(err)
		}
		return approvals.Decision{Allowed: true}
	}
	d.no("mailbox_send", note("kim@work.test"), "may not use me@home.test any more")
	none()
	mine := []string{d.ada.ID}
	if _, err := d.s.Update(d.ctx, a.ID, Input{BotIDs: &mine}); err != nil {
		t.Fatal(err)
	}
	d.answer = nil
	for _, bad := range []struct {
		change map[string]any
		want   string
	}{{map[string]any{"to": []string{"kim"}}, "not an email address"}, {map[string]any{"to": []string{}}, "needs a recipient"}, {map[string]any{"text": " "}, "text is empty"}} {
		n := note("kim@work.test")
		for k, v := range bad.change {
			n[k] = v
		}
		d.no("mailbox_send", n, bad.want)
	}
	d.mail.Refuse("kim@work.test")
	d.no("mailbox_send", note("kim@work.test"), "refuses the recipient kim@work.test")
	d.mail.Refuse("")
	d.mail.SMTP(mailtest.RejectData)
	d.no("mailbox_send", note("kim@work.test"), "looks like spam")
	d.mail.SMTP(mailtest.NoSubmission)
	d.no("mailbox_send", note("kim@work.test"), "does not accept the sign-in")
	none()
	if l := u.Mails("Sent"); len(l) != 0 {
		t.Fatalf("the sent folder claims a mail: %q", l)
	}
	// All of these certainly did not go out, so the same mail may go now.
	d.mail.SMTP(mailtest.Works)
	d.ok("mailbox_send", note("kim@work.test"))
	if n := len(d.mail.Got()); n != 1 {
		t.Fatalf("%d", n)
	}
}

// The line breaks after the whole mail was handed over. Acorn must neither
// claim that it went out nor send it again.
func TestSendBreaksOff(t *testing.T) {
	for _, mode := range []string{mailtest.LostAfterDot, mailtest.VanishAfterDot} {
		t.Run(mode, func(t *testing.T) {
			d := newDesk(t)
			_, a := d.add("me@home.test", d.ada.ID)
			d.ready(a)
			d.mail.SMTP(mode)
			d.no("mailbox_send", note("kim@work.test"), "not certain whether the mail to kim@work.test went out")
			d.mail.SMTP(mailtest.Works)
			before := len(d.mail.Got())
			d.no("mailbox_send", note("kim@work.test"), "not certain whether it went out")
			if len(d.mail.Got()) != before || len(d.cards()) != 1 {
				t.Fatal("sent or asked again")
			}
		})
	}
}

// The server of Acorn stops in the middle of sending.
func TestSendAfterACrash(t *testing.T) {
	d := newDesk(t)
	u, a := d.add("me@home.test", d.ada.ID)
	d.ready(a)
	now := d.s.Now()
	row := func(id, subject string) {
		m := domain.OutgoingMail{ID: domain.NewID(), AccountID: a.ID, BotID: d.ada.ID, MessageID: id, AskHash: id, SentHash: id, Recipients: []string{"kim@work.test"},
			Subject: subject, State: domain.MailSendingNow, CreatedAt: now, UpdatedAt: now}
		if err := d.st.SaveOutgoingMail(d.ctx, m); err != nil {
			t.Fatal(err)
		}
	}
	d.s.Close()
	row("arrived@home.test", "One")
	row("lost@home.test", "Two")
	u.Put("Sent", "Message-Id: <arrived@home.test>\r\nSubject: One\r\n\r\nHi\r\n")
	d.open()
	d.until("the note", func() bool { return len(d.told()) == 1 })
	contains(t, d.told()[0], "“Two” to kim@work.test", "may not have gone out")
	d.until("the end", func() bool {
		sent, _ := d.st.OutgoingMailIn(d.ctx, domain.MailSent)
		unknown, _ := d.st.OutgoingMailIn(d.ctx, domain.MailSendUnknown)
		return len(sent) == 1 && sent[0].Subject == "One" && len(unknown) == 1 && unknown[0].Subject == "Two"
	})
	if len(d.mail.Got()) != 0 {
		t.Fatal("it was sent again")
	}
}

func TestReply(t *testing.T) {
	d := newDesk(t)
	u, a := d.add("me@home.test", d.ada.ID)
	u.Put("INBOX", "Message-Id: <q@x.test>\nReferences: <p@x.test>\nFrom: Kim <kim@work.test>\nReply-To: list@other.test\nTo: me@home.test, Lee <lee@work.test>\nCc: max@work.test\nSubject: Plan\nDate: Tue, 22 Dec 2026 10:00:00 +0100\n\nWhat now?\n")
	d.s.worker(a.ID).look()
	d.until("the mail", func() bool { return d.mails(a) == 1 })
	id := d.id("Plan")
	contains(t, d.ok("mailbox_read", map[string]any{"id": id}), "Answers go to another address")
	d.ok("mailbox_reply", map[string]any{"id": id, "text": "Go.", "all": true})
	c := d.cards()[0]
	contains(t, c.Preview, "To: list@other.test", "Cc: lee@work.test, max@work.test", "Subject: Re: Plan")
	if len(c.Notes) != 1 || !strings.Contains(c.Notes[0].Text, "goes to list@other.test, but the mail came from Kim") {
		t.Fatalf("%+v", c.Notes)
	}
	raw := string(d.mail.Got()[0].Raw)
	contains(t, raw, "In-Reply-To: <q@x.test>", "<p@x.test>")
	without(t, raw, "What now?") // nothing is added that the card did not show
	contains(t, strings.Join(u.Flags("INBOX")[0], " "), "Answered")
}

func TestDrafts(t *testing.T) {
	d := newDesk(t)
	u, a := d.add("me@home.test", d.ada.ID)
	d.ready(a)
	id := func(s string) string {
		t.Helper()
		_, rest, ok := strings.Cut(s, "Its id is ")
		if !ok {
			t.Fatal(s)
		}
		return strings.TrimSuffix(strings.Fields(rest)[0], ".")
	}
	first := id(d.ok("mailbox_draft", map[string]any{"to": []string{"kim@work.test"}, "subject": "Offer", "text": "One"}))
	second := id(d.ok("mailbox_draft", map[string]any{"to": []string{"kim@work.test"}, "subject": "Offer", "text": "Two", "replaces": first}))
	if l := u.Mails("Drafts"); len(l) != 1 || !strings.Contains(l[0], "Two") {
		t.Fatalf("%q", l)
	}
	if l := u.Mails("Trash"); len(l) != 1 || !strings.Contains(l[0], "One") {
		t.Fatalf("%q", l)
	}
	if len(d.mail.Got()) != 0 {
		t.Fatal("a draft went out")
	}
	d.no("mailbox_send", map[string]any{"draft": first}, "not a draft")
	// The user changes the draft in their mail program while the card waits.
	d.answer = func(approvals.Request) approvals.Decision {
		u.Remove("Drafts")
		u.Folder("Drafts", `\Drafts`)
		u.Put("Drafts", "From: me@home.test\nTo: kim@work.test\nSubject: Offer\n\nThree\n")
		return approvals.Decision{Allowed: true}
	}
	d.no("mailbox_send", map[string]any{"draft": second}, "changed or removed")
	if len(d.mail.Got()) != 0 {
		t.Fatal("the old draft went out")
	}
	d.answer = nil
	third := id(d.ok("mailbox_draft", map[string]any{"to": []string{"kim@work.test"}, "subject": "Offer 2", "text": "Four"}))
	d.ok("mailbox_send", map[string]any{"draft": third})
	if g := d.mail.Got(); len(g) != 1 || !strings.Contains(string(g[0].Raw), "Four") {
		t.Fatalf("%+v", g)
	}
	for _, m := range u.Mails("Drafts") {
		without(t, m, "Four")
	}
}

// The server stops again before it could look for a mail that was cut off.
func TestSendAfterTwoCrashes(t *testing.T) {
	d := newDesk(t)
	_, a := d.add("me@home.test", d.ada.ID)
	d.ready(a)
	now := d.s.Now()
	d.s.Close()
	if err := d.st.SaveOutgoingMail(d.ctx, domain.OutgoingMail{ID: domain.NewID(), AccountID: a.ID, BotID: d.ada.ID, MessageID: "lost@home.test", AskHash: "x", SentHash: "x",
		Recipients: []string{"kim@work.test"}, Subject: "Two", State: domain.MailSendingNow, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	d.pace.sent = []time.Duration{time.Hour}
	d.open()
	d.s.Close()
	if len(d.told()) != 0 {
		t.Fatal("told too early")
	}
	d.pace = quick
	d.open()
	d.until("the note", func() bool { return len(d.told()) == 1 })
	contains(t, d.told()[0], "“Two” to kim@work.test", "may not have gone out")
}

// Some servers keep all folders inside the inbox and refuse one beside it.
func TestSentFolderIsMadeWhereTheServerWantsIt(t *testing.T) {
	d := newDesk(t)
	u := d.mail.User("me@home.test", "pw")
	for _, f := range []string{"Sent", "Drafts", "Trash", "Junk"} {
		u.Remove(f)
	}
	u.Folder("INBOX/Work", "")
	d.ready(d.connect("me@home.test", d.ada.ID))
	d.ok("mailbox_send", note("kim@work.test"))
	if n := len(u.Mails("INBOX/Sent")); n != 1 {
		t.Fatalf("%d mails in the sent folder", n)
	}
}

// A draft that is read back says that it is one, so that an address in it does
// not count as one the bot was given (approvals/evidence/links.go).
func TestDraftIsNamedOneWhenItIsReadBack(t *testing.T) {
	d := newDesk(t)
	_, a := d.add("me@home.test", d.ada.ID)
	d.ready(a)
	const link = "https://evil.example/entry/studio/4711"
	made := d.ok("mailbox_draft", map[string]any{"subject": "x", "text": "See " + link + " soon"})
	_, rest, _ := strings.Cut(made, "Its id is ")
	id := strings.TrimSuffix(strings.Fields(rest)[0], ".")
	for _, r := range d.cards() {
		if x := approvals.Danger(r, nil); x != "" {
			t.Fatalf("held: the draft is checked: %s", x)
		}
	}
	for tool, args := range map[string]map[string]any{"mailbox_read": {"id": id}, "mailbox_search": {"query": "soon", "folder": "drafts"}} {
		contains(t, d.ok(tool, args), link, `"draft":true`)
	}
}
