package mailaccounts

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"acorn/internal/mailbox"
	"acorn/internal/mailbox/mailtest"
)

// The first copy of a large folder takes minutes. What is there already can
// be used in the meantime.
func TestMailIsUsableDuringTheFirstCopy(t *testing.T) {
	d := newDesk(t)
	u := d.mail.User("me@home.test", "pw")
	for i := range 200 {
		u.Put("INBOX", mailtest.Mail(fmt.Sprint("m", i), "kim@work.test", "me@home.test", fmt.Sprint("Report ", i), "text"))
	}
	g := d.gate("BODYSTRUCTURE")
	in := d.input("me@home.test", "pw", d.ada.ID)
	in.IMAP.Port = g.port
	a, err := d.s.Add(d.ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	<-g.held
	g.free <- struct{}{}
	<-g.held // the second part waits, the first one is there
	id := d.id("Report 199")
	out := g.during(func() string {
		return text(d.callAs(d.ada, "mailbox_mark", map[string]any{"ids": []string{id}, "read": true}))
	})
	if d.s.copy.state(d.ctx, a.ID).Complete {
		t.Fatal("the copy was complete before the call came through")
	}
	contains(t, out, "Marked 1 mail as read")
	contains(t, strings.Join(u.Flags("INBOX")[199], " "), "Seen")
	g.open(d.ctx)
	d.ready(a)
	if n := d.mails(a); n != 200 {
		t.Fatalf("%d mails", n)
	}
}

// A mail that a search brought from a folder before the copy came to it keeps
// its id.
func TestOlderMailStaysFoundDuringTheFirstCopy(t *testing.T) {
	d := newDesk(t)
	u := d.mail.User("me@home.test", "pw")
	for i := range 200 {
		u.Put("INBOX", mailtest.Mail(fmt.Sprint("m", i), "kim@work.test", "me@home.test", fmt.Sprint("Report ", i), "text"))
	}
	u.PutAt("Sent", mailtest.Mail("old", "me@home.test", "kim@work.test", "Contract", "text"), d.s.Now().AddDate(-2, 0, 0))
	g := d.gate("BODYSTRUCTURE")
	in := d.input("me@home.test", "pw", d.ada.ID)
	in.IMAP.Port = g.port
	a, err := d.s.Add(d.ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	<-g.held
	out := g.during(func() string {
		return text(d.callAs(d.ada, "mailbox_search", map[string]any{"subject": "Contract", "older": true}))
	})
	if d.s.copy.state(d.ctx, a.ID).Complete {
		t.Fatal("the copy was complete before the search came through")
	}
	contains(t, out, "Contract")
	g.open(d.ctx)
	d.ready(a)
	contains(t, d.ok("mailbox_search", map[string]any{"subject": "Contract"}), "Contract")
}

// A call writes its result into variables of the caller, so it must not
// return while the work goes on.
func TestACallWaitsForWhatItBegan(t *testing.T) {
	d := newDesk(t)
	_, a := d.add("me@home.test", d.ada.ID)
	d.ready(a)
	ctx, cancel := context.WithCancel(d.ctx)
	began, free, done := make(chan struct{}), make(chan struct{}), false
	go func() {
		<-began
		cancel()
		time.Sleep(20 * time.Millisecond)
		close(free)
	}()
	if err := d.s.with(ctx, a.ID, func(*mailbox.Conn) error {
		close(began)
		<-free
		done = true
		return nil
	}); err != nil || !done {
		t.Fatalf("done %v, err %v", done, err)
	}
	// What has not begun is given up, and never begins.
	hold, on := make(chan struct{}), make(chan struct{})
	go func() {
		_ = d.s.with(d.ctx, a.ID, func(*mailbox.Conn) error { close(on); <-hold; return nil })
	}()
	<-on
	ctx, cancel = context.WithTimeout(d.ctx, 10*time.Millisecond)
	defer cancel()
	if err := d.s.with(ctx, a.ID, func(*mailbox.Conn) error { t.Error("it ran for nobody"); return nil }); err == nil {
		t.Fatal("no error")
	}
	close(hold)
	if err := d.s.with(d.ctx, a.ID, func(*mailbox.Conn) error { return nil }); err != nil {
		t.Fatal(err)
	}
}

// A trigger that asks while an account is being deleted must not bring its
// connection back.
func TestDeletedAccountStaysDisconnected(t *testing.T) {
	d := newDesk(t)
	_, a := d.add("me@home.test", d.ada.ID)
	d.ready(a)
	busy, free := make(chan struct{}), make(chan struct{})
	go func() {
		_ = d.s.with(d.ctx, a.ID, func(*mailbox.Conn) error { close(busy); <-free; return nil })
	}()
	<-busy
	deleted := make(chan error, 1)
	go func() { deleted <- d.s.Delete(d.ctx, a.ID) }()
	d.until("the end of the worker to begin", func() bool { return d.s.worker(a.ID) == nil })
	asked := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(d.ctx, 5*time.Second)
		defer cancel()
		asked <- d.s.with(ctx, a.ID, func(*mailbox.Conn) error { return nil })
	}()
	if err := <-asked; err == nil {
		t.Error("the call reached the mailbox of a deleted account")
	}
	close(free)
	if err := <-deleted; err != nil {
		t.Fatal(err)
	}
	if d.s.worker(a.ID) != nil {
		t.Fatal("the account is connected again")
	}
}

func TestBackoff(t *testing.T) {
	b := backoff{timing: timing{retry: []time.Duration{1, 2, 3}, signIn: []time.Duration{10, 20}, slow: 100}}
	for i, want := range []time.Duration{1, 2, 3, 3} {
		if got := b.failed(); got != want {
			t.Errorf("connection %d: %d, want %d", i, got, want)
		}
	}
	for i, want := range []time.Duration{10, 20, 100, 100} {
		if got, again := b.signInRefused(false); got != want || again != (want < 100) {
			t.Errorf("sign-in %d: %d %v, want %d", i, got, again, want)
		}
	}
	b.refused = 0
	if got, again := b.signInRefused(true); got != 100 || again {
		t.Errorf("a final no: %d %v", got, again)
	}
	if got, again := b.signInRefused(false); got != 100 || again {
		t.Errorf("after a final no: %d %v", got, again)
	}
}
