package mailbox

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"acorn/internal/mailbox/mailtest"
)

// inbox returns a mailbox at a server and a connection to it.
func inbox(t *testing.T) (*mailtest.User, *Conn) {
	t.Helper()
	s := mailtest.New(t)
	u := s.User("me@x.test", "pw")
	return u, dialTest(t, imapOf(s, "me@x.test", "pw"))
}

func simple(id, subject string) string {
	return mailtest.Mail(id, "Anna Lee <anna@x.test>", "me@x.test", subject, "Hello")
}

func TestNewMailComesOnce(t *testing.T) {
	u, c := inbox(t)
	u.Put("INBOX", simple("0", "old"))
	now := time.Now()
	ms, _, cur, err := c.New("", Cursor{}, now)
	if err != nil || len(ms) != 0 || cur.LastUID == 0 {
		t.Fatalf("the first check must only take the end: %v %+v %v", ms, cur, err)
	}
	if ms, _, cur, err = c.New("", cur, now); err != nil || len(ms) != 0 {
		t.Fatalf("nothing came: %v %v", ms, err)
	}
	u.Put("INBOX", simple("1", "Invoice 7"))
	u.Put("INBOX", simple("2", "=?utf-8?q?Gr=C3=BC=C3=9Fe?="))
	ms, _, next, err := c.New("", cur, now)
	if err != nil || len(ms) != 2 || ms[0].Subject != "Invoice 7" || ms[1].Subject != "Grüße" || ms[0].ID != "1@x.test" || ms[0].Text != "Hello" {
		t.Fatalf("got %+v %v", ms, err)
	}
	// A check that was not saved (a crash) gives the same mails again.
	if again, _, _, _ := c.New("", cur, now); len(again) != 2 || again[0].ID != ms[0].ID {
		t.Fatalf("again %+v", again)
	}
	if ms, _, _, _ = c.New("", next, now); len(ms) != 0 {
		t.Fatalf("told twice: %+v", ms)
	}
	for _, f := range u.Flags("INBOX") {
		if slices.Contains(f, "\\Seen") {
			t.Error("mails were marked as read")
		}
	}
	if ms, err := c.Recent("", 2); err != nil || len(ms) != 2 || ms[0].Subject != "Grüße" {
		t.Fatalf("recent %+v %v", ms, err)
	}
}

func TestNewMailNamesWhatCannotBeRead(t *testing.T) {
	u, c := inbox(t)
	_, _, cur, _ := c.New("", Cursor{}, time.Now())
	u.Put("INBOX", simple("1", "one"))
	bad := u.Put("INBOX", simple("2", "two"))
	u.Damage("INBOX", bad, mailtest.Unreadable)
	ms, failed, next, err := c.New("", cur, time.Now())
	if err != nil || len(ms) != 1 || !slices.Equal(failed, []uint32{bad}) || next.LastUID != bad {
		t.Fatalf("%+v, failed %v, %+v, %v", ms, failed, next, err)
	}
}

func TestManyMailsComeInParts(t *testing.T) {
	u, c := inbox(t)
	_, _, cur, _ := c.New("", Cursor{}, time.Now())
	for i := range maxPerCheck + 7 {
		u.Put("INBOX", simple(fmt.Sprint(i), fmt.Sprint(i)))
	}
	var got []string
	for i := range 3 {
		ms, _, next, err := c.New("INBOX", cur, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		if next.More != (i == 0) {
			t.Errorf("check %d: more is %v", i, next.More)
		}
		for _, m := range ms {
			got = append(got, m.Subject)
		}
		cur = next
	}
	if len(got) != maxPerCheck+7 || got[0] != "0" || got[len(got)-1] != fmt.Sprint(maxPerCheck+6) || len(slices.Compact(slices.Sorted(slices.Values(got)))) != len(got) {
		t.Fatalf("%d mails: %v", len(got), got)
	}
}

func TestFolderNumberedAnew(t *testing.T) {
	u, c := inbox(t)
	now := time.Now()
	u.PutAt("INBOX", simple("0", "before"), now.Add(-time.Hour))
	_, _, cur, _ := c.New("", Cursor{}, now)
	u.Put("INBOX", simple("1", "after"))
	u.Renumber("INBOX")
	ms, _, next, err := c.New("", cur, now)
	if err != nil || len(ms) != 1 || ms[0].Subject != "after" || next.Validity == cur.Validity {
		t.Fatalf("got %+v %+v %v", ms, next, err)
	}
}

func TestFoldersAndTheirRoles(t *testing.T) {
	u, c := inbox(t)
	u.Folder("Archiv", "")
	u.Folder("Projekte/Archiv", "")
	fs, err := c.Folders()
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range fs {
		got = append(got, f.Name+"="+f.Role)
	}
	want := []string{"INBOX=inbox", "Archiv=archive", "Drafts=drafts", "Junk=junk", "Projekte/Archiv=", "Sent=sent", "Trash=trash"}
	if !slices.Equal(got, want) {
		t.Fatalf("%q", got)
	}
}

func TestGuess(t *testing.T) {
	if p, known := Guess("x@hotmail.com"); !known || p.Auth != "microsoft" {
		t.Fatalf("%+v", p)
	}
	if p, known := Guess("Me@GoogleMail.com"); !known || p.Host != "imap.gmail.com" || p.PasswordURL == "" {
		t.Fatalf("%+v", p)
	}
	if p, known := Guess("me@firma.example"); known || p.Host != "imap.firma.example" {
		t.Fatalf("%+v", p)
	}
}
