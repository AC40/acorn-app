package mailbox

import (
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-imap"
	"github.com/emersion/go-imap/backend/memory"
	"github.com/emersion/go-imap/client"
	"github.com/emersion/go-imap/server"

	"acorn/internal/appevents"
)

// start runs a real IMAP server on this machine with one user.
func start(t *testing.T) (Account, func(raw string)) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := server.New(memory.New())
	s.AllowInsecureAuth = true
	go s.Serve(l)
	t.Cleanup(func() { s.Close() })
	a := Account{Address: "username", Password: "password", Host: "127.0.0.1", Port: l.Addr().(*net.TCPAddr).Port, Plain: true}
	return a, func(raw string) {
		t.Helper()
		err := a.with(context.Background(), func(c *client.Client) error {
			return c.Append("INBOX", nil, time.Now(), strings.NewReader(strings.ReplaceAll(raw, "\n", "\r\n")))
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

// The checks as a caller without an open connection would make them.
func (a Account) with(ctx context.Context, f func(*client.Client) error) error {
	c, err := Dial(ctx, a)
	if err != nil {
		return err
	}
	defer c.Close()
	return f(c.c)
}

func New(ctx context.Context, a Account, folder string, cur Cursor, now time.Time) (ms []appevents.Mail, next Cursor, err error) {
	c, err := Dial(ctx, a)
	if err != nil {
		return nil, cur, err
	}
	defer c.Close()
	return c.New(folder, cur, now)
}

func Recent(ctx context.Context, a Account, folder string, n int) ([]appevents.Mail, error) {
	c, err := Dial(ctx, a)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	return c.Recent(folder, n)
}

func Folders(ctx context.Context, a Account) (out []string, err error) {
	c, err := Dial(ctx, a)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	fs, err := c.Folders()
	for _, f := range fs {
		out = append(out, f.Name)
	}
	return out, err
}

func Parse(raw []byte) appevents.Mail { return ParseMessage(raw).Event("") }

func simple(id, subject string) string {
	return fmt.Sprintf("Message-Id: <%s@x>\nFrom: Anna Lee <anna@example.com>\nTo: me@home.org\nSubject: %s\nDate: Tue, 22 Dec 2026 10:00:00 +0100\n\nHello\n", id, subject)
}

func TestNewMailComesOnce(t *testing.T) {
	a, put := start(t)
	ctx, now := context.Background(), time.Now()
	ms, cur, err := New(ctx, a, "", Cursor{}, now)
	if err != nil || len(ms) != 0 || cur.LastUID == 0 {
		t.Fatalf("the first check must only take the end: %v %+v %v", ms, cur, err)
	}
	if ms, cur, err = New(ctx, a, "", cur, now); err != nil || len(ms) != 0 {
		t.Fatalf("nothing came: %v %v", ms, err)
	}
	put(simple("1", "Invoice 7"))
	put(simple("2", "=?utf-8?q?Gr=C3=BC=C3=9Fe?="))
	ms, next, err := New(ctx, a, "", cur, now)
	if err != nil || len(ms) != 2 || ms[0].Subject != "Invoice 7" || ms[1].Subject != "Grüße" || ms[0].ID != "1@x" || ms[0].Text != "Hello" {
		t.Fatalf("got %+v %v", ms, err)
	}
	// A check that was not saved (a crash) gives the same mails again.
	if again, _, _ := New(ctx, a, "", cur, now); len(again) != 2 || again[0].ID != ms[0].ID {
		t.Fatalf("again %+v", again)
	}
	if ms, _, _ = New(ctx, a, "", next, now); len(ms) != 0 {
		t.Fatalf("told twice: %+v", ms)
	}
	// Reading changes nothing in the mailbox.
	_ = a.with(ctx, func(c *client.Client) error {
		crit := imap.NewSearchCriteria()
		crit.WithoutFlags = []string{imap.SeenFlag}
		_, _ = c.Select("INBOX", true)
		if ids, err := c.Search(crit); err != nil || len(ids) != 2 {
			t.Errorf("mails were marked as read: %v %v", ids, err)
		}
		return nil
	})
	if ms, err := Recent(ctx, a, "", 2); err != nil || len(ms) != 2 || ms[0].Subject != "Grüße" {
		t.Fatalf("recent %+v %v", ms, err)
	}
}

func TestManyMailsComeInParts(t *testing.T) {
	a, put := start(t)
	ctx := context.Background()
	_, cur, _ := New(ctx, a, "", Cursor{}, time.Now())
	for i := range maxPerCheck + 7 {
		put(simple(fmt.Sprint(i), fmt.Sprint(i)))
	}
	var got []string
	for range 3 {
		ms, next, err := New(ctx, a, "INBOX", cur, time.Now())
		if err != nil {
			t.Fatal(err)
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
	a, put := start(t)
	ctx := context.Background()
	time.Sleep(1100 * time.Millisecond) // the server's own first mail is older
	_, cur, _ := New(ctx, a, "", Cursor{}, time.Now())
	put(simple("1", "after"))
	cur.Validity += 5
	ms, next, err := New(ctx, a, "", cur, time.Now())
	if err != nil || len(ms) != 1 || ms[0].Subject != "after" || next.Validity == cur.Validity {
		t.Fatalf("got %+v %+v %v", ms, next, err)
	}
}

func TestErrorsAreClear(t *testing.T) {
	a, _ := start(t)
	ctx := context.Background()
	if fs, err := Folders(ctx, a); err != nil || !slices.Equal(fs, []string{"INBOX"}) {
		t.Fatalf("folders %v %v", fs, err)
	}
	bad := a
	bad.Password = "wrong"
	if _, err := Folders(ctx, bad); !errors.Is(err, ErrSignIn) {
		t.Fatalf("wrong password: %v", err)
	}
	if _, _, err := New(ctx, a, "Nope", Cursor{}, time.Now()); err == nil || !strings.Contains(err.Error(), `"Nope"`) {
		t.Fatalf("missing folder: %v", err)
	}
	if p, known := Guess("x@hotmail.com"); !known || p.Auth != "microsoft" {
		t.Fatalf("hotmail: %+v", p)
	}
	ended, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := Folders(ended, a); err == nil {
		t.Fatal("an ended context must stop it")
	}
}

func TestParse(t *testing.T) {
	m := Parse([]byte(strings.ReplaceAll(`From: =?iso-8859-1?q?J=F6rg?= <j@firma.de>
To: a@b.c, "Team, All" <team@b.c>
Subject: Report
Content-Type: multipart/mixed; boundary=B

--B
Content-Type: multipart/alternative; boundary=C

--C
Content-Type: text/html; charset=iso-8859-1
Content-Transfer-Encoding: quoted-printable

<p>Sch=F6n</p><blockquote>old</blockquote>
--C--
--B
Content-Type: application/pdf
Content-Disposition: attachment; filename="report.pdf"

xx
--B--
`, "\n", "\r\n")))
	if m.From != "Jörg <j@firma.de>" || m.Text != "Schön" || len(m.To) != 2 || !slices.Equal(m.Attachments, []string{"report.pdf"}) {
		t.Fatalf("got %+v", m)
	}
	// Cut off in the middle: the text that is there still counts.
	cut := Parse([]byte("Subject: Long\r\nContent-Type: multipart/mixed; boundary=B\r\n\r\n--B\r\nContent-Type: text/plain\r\n\r\nThe start"))
	if cut.Subject != "Long" || cut.Text != "The start" {
		t.Fatalf("cut %+v", cut)
	}
	if b := Parse([]byte("no mail at all")); b.Text == "" {
		t.Fatalf("broken %+v", b)
	}
}

func TestGuess(t *testing.T) {
	if p, known := Guess("Me@GoogleMail.com"); !known || p.Host != "imap.gmail.com" || p.PasswordURL == "" {
		t.Fatalf("%+v", p)
	}
	if p, known := Guess("me@firma.example"); known || p.Host != "imap.firma.example" {
		t.Fatalf("%+v", p)
	}
}
