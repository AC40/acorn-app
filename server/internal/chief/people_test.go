package chief

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"acorn/internal/domain"
	"acorn/internal/mailbox"
	"acorn/internal/senders"
)

// The people of the tests: the user has promised something to Anna, Tarek is a
// colleague, and Eve is a stranger who wants to change it.
const (
	me    = "me@studio.example"
	anna  = "anna@muster.example"
	tarek = "tarek@studio.example"
	niels = "niels@hotels.example"
	eve   = "eve@evil.example"
)

// mailFrom is what a session has read when mails of these addresses arrived.
func mailFrom(addresses ...string) []domain.OutsideMark {
	return []domain.OutsideMark{{Kind: "mail", Senders: addresses}}
}

// copiedMail stands in for the mail from before Acorn looked at senders. The
// user has written to each of them. A name is found in any part of the From
// line, as the real one does.
type copiedMail []string

func (c copiedMail) Met(_ context.Context, address string, _ time.Time) (int, time.Time, bool) {
	return 0, time.Time{}, slices.ContainsFunc(c, func(from string) bool { return strings.EqualFold(mailbox.AddressOf(from), address) })
}

func (c copiedMail) Named(_ context.Context, name string, _ time.Time) (out []string) {
	for _, from := range c {
		if strings.Contains(strings.ToLower(from), strings.ToLower(name)) {
			out = append(out, strings.ToLower(mailbox.AddressOf(from)))
		}
	}
	return out
}

// senderFixture is a chief of staff with the real check of senders. copied is
// who wrote before Acorn looked.
func senderFixture(t *testing.T, copied ...string) (*fixture, *senders.Service) {
	t.Helper()
	f := newFixture(t)
	f.mail.accounts[0].Address = me
	f.on()
	look := senders.New(f.st, copiedMail(copied))
	f.Partner, f.Wrote, f.Familiar = look.Partner, look.Wrote, look.Familiar
	return f, look
}

// see is what Acorn says about the sender of a mail.
func (f *fixture) see(look *senders.Service, from, to string) string {
	return look.Look(f.t.Context(), senders.Mail{Key: domain.NewID(), From: from, To: []string{to}, At: f.now, Account: me, Sent: strings.Contains(from, me)})
}

// promise is what the user promised in a chat with no text of others.
func (f *fixture) promise(who, due string) domain.WorkItem {
	f.t.Helper()
	f.user, f.from = true, nil
	f.call("", "work_add", map[string]any{"what": "Send the contract", "who": who, "due": due})
	return f.only()
}

// newMail starts a run for a new mail.
func (f *fixture) newMail(from, text string) {
	f.user, f.from = false, mailFrom(strings.ToLower(addressRE.FindString(from)))
	f.mail.letters = append(f.mail.letters, domain.Letter{ID: domain.NewID(), From: from, To: me, Text: text, At: f.now})
}

// only is the one piece of work on the list.
func (f *fixture) only() domain.WorkItem {
	f.t.Helper()
	open, err := f.st.OpenWork(f.t.Context(), f.bot.ID)
	if err != nil || len(open) != 1 {
		f.t.Fatalf("%+v %v", open, err)
	}
	return open[0]
}

func (f *fixture) stored(id string) domain.WorkItem {
	f.t.Helper()
	w, err := f.st.Work(f.t.Context(), id)
	if err != nil {
		f.t.Fatal(err)
	}
	return w
}

// reminds says whether the user hears of work before it is due.
func (f *fixture) reminds(id, until string) bool {
	f.t.Helper()
	set, err := f.Settings(f.t.Context(), f.bot.ID)
	if err != nil {
		f.t.Fatal(err)
	}
	due, _, err := f.dueNow(f.t.Context(), set, date(until))
	if err != nil {
		f.t.Fatal(err)
	}
	return slices.ContainsFunc(due, func(w domain.WorkItem) bool { return w.ID == id })
}

// claimed is work that a colleague says is over, on the morning of its day.
func claimed(t *testing.T, what string) (*fixture, domain.WorkItem) {
	t.Helper()
	f, _ := senderFixture(t)
	f.user, f.from = true, nil
	f.call("", "work_add", map[string]any{"what": what, "who": "Anna Sommer", "due": "2030-03-14 18:00"})
	w := f.only()
	f.newMail("Tarek <"+tarek+">", "She does not need it.")
	f.call(NameMail, "work_done", map[string]any{"id": w.ID, "how": "not needed"})
	if w = f.stored(w.ID); w.ClaimState != domain.ClaimedDone {
		t.Fatalf("%+v", w)
	}
	f.now = date("2030-03-14 07:00")
	return f, w
}

// briefed is a brief that reaches the user with this text.
func (f *fixture) briefed(text string) string {
	f.t.Helper()
	r := f.routines()[NameBrief]
	in := f.context(r, "")
	f.Reported(f.t.Context(), f.bot.ID, r, text)
	return in
}
