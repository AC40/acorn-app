package mailbox

import (
	"bufio"
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-message/mail"

	"acorn/internal/domain"
	"acorn/internal/mailbox/mailtest"
)

func dialTest(t *testing.T, a Account) *Conn {
	t.Helper()
	c, err := Dial(t.Context(), a)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	return c
}

func imapOf(s *mailtest.Server, addr, pw string) Account {
	return Account{Address: addr, Password: pw, Host: s.Host, Port: s.IMAPPort, Security: "none"}
}

func smtpOf(s *mailtest.Server, addr, pw string) Account {
	return Account{Address: addr, Password: pw, Host: s.Host, Port: s.SMTPPort, Security: "none"}
}

var odd = []struct {
	name, raw     string
	subject, from string
	text          []string
	files         []string
}{
	{"windows-1252 in base64", "From: =?windows-1252?Q?J=F6rg_M=FCller?= <j@x.test>\nSubject: =?iso-8859-1?B?R3L832U=?=\nContent-Type: text/plain; charset=windows-1252\nContent-Transfer-Encoding: base64\n\nUHJlaXM6IDUwIIAg/HJlciBXZWc=\n",
		"Grüße", "Jörg Müller <j@x.test>", []string{"Preis: 50 € ürer Weg"}, nil},
	{"unknown charset", "From: a@x.test\nSubject: Hi\nContent-Type: text/plain; charset=x-nonsense-7\nContent-Transfer-Encoding: 8bit\n\nSch\xf6nen Tag\n", "Hi", "a@x.test", []string{"Schönen Tag"}, nil},
	{"no charset, raw bytes in the header", "From: J\xf6rg <a@x.test>\nSubject: \xdcber uns\n\nna\xefve\n", "Über uns", "Jörg <a@x.test>", []string{"naïve"}, nil},
	{"says ascii, is utf-8", "From: a@x.test\nSubject: x\nContent-Type: text/plain; charset=us-ascii\n\n10 € für dich\n", "x", "a@x.test", []string{"10 € für dich"}, nil},
	{"japanese", "From: a@x.test\nSubject: =?ISO-2022-JP?B?GyRCRnxLXDhsGyhC?=\nContent-Type: text/plain; charset=ISO-2022-JP\n\n\x1b$BF|K\\8l\x1b(B\n", "日本語", "a@x.test", []string{"日本語"}, nil},
	{"html only, files with long names", `From: a@x.test
Subject: Files
Content-Type: multipart/mixed; boundary="b1"

--b1
Content-Type: text/html; charset=utf-8
Content-Transfer-Encoding: quoted-printable

<p>Hallo <b>du</b></p><blockquote>alt</blockquote>
--b1
Content-Type: application/pdf; name="=?utf-8?Q?Rechnung_M=C3=A4rz.pdf?="
Content-Disposition: attachment; filename="=?utf-8?Q?Rechnung_M=C3=A4rz.pdf?="
Content-Transfer-Encoding: base64

JVBERi0=
--b1
Content-Type: application/octet-stream
Content-Disposition: attachment; filename*0*=utf-8''%C3%9Cber; filename*1*=sicht%20

AAAA
--b1--
`, "Files", "a@x.test", []string{"Hallo du", "> alt"}, []string{"Rechnung März.pdf", "Übersicht"}},
	{"text around a picture", `From: a@x.test
Subject: Pic
Content-Type: multipart/mixed; boundary=b

--b
Content-Type: text/plain; charset=utf-8

before
--b
Content-Type: image/png; name="a.png"
Content-Disposition: inline; filename="a.png"
Content-Transfer-Encoding: base64

AAAA
--b
Content-Type: text/plain; charset=utf-8

after
--b--
`, "Pic", "a@x.test", []string{"before", "after"}, []string{"a.png"}},
	{"forwarded as a file", `From: a@x.test
Subject: Fwd
Content-Type: multipart/mixed; boundary=b

--b
Content-Type: text/plain

see this
--b
Content-Type: message/rfc822

From: c@x.test
Subject: inner
Content-Type: text/plain

inner text
--b--
`, "Fwd", "a@x.test", []string{"see this"}, []string{"file-2.eml"}},
	{"only a stub in plain text", "From: a@x.test\nSubject: News\nContent-Type: multipart/alternative; boundary=b\n\n--b\nContent-Type: text/plain\n\nPlease use an HTML program.\n--b\nContent-Type: text/html\n\n<p>The real news</p>" + strings.Repeat("<p>more</p>\n", 400) + "\n--b--\n",
		"News", "a@x.test", []string{"The real news"}, nil},
	{"forwarded in the text", "From: a@x.test\nSubject: Fwd: Offer\n\nFor you\n\n---------- Forwarded message ----------\nFrom: c@x.test\nSubject: Offer\n\nIt costs 5.\n", "Fwd: Offer", "a@x.test", []string{"For you", "It costs 5."}, nil},
}

func TestOddMails(t *testing.T) {
	s := mailtest.New(t)
	u := s.User("me@x.test", "pw")
	var uids []uint32
	for _, o := range odd {
		uids = append(uids, u.Put("INBOX", o.raw))
	}
	c := dialTest(t, imapOf(s, "me@x.test", "pw"))
	if _, err := c.Open("INBOX", false); err != nil {
		t.Fatal(err)
	}
	ms, failed, err := c.Messages(uids)
	if err != nil || len(failed) != 0 || len(ms) != len(odd) {
		t.Fatalf("%d mails, failed %v, %v", len(ms), failed, err)
	}
	for i, o := range odd {
		whole := ParseMessage([]byte(strings.ReplaceAll(o.raw, "\n", "\r\n")))
		for how, m := range map[string]Message{"server": ms[i], "whole": whole} {
			var files []string
			for _, f := range m.Files {
				files = append(files, f.Name)
			}
			if m.Subject != o.subject || !slices.Equal(m.From, []string{o.from}) || !slices.Equal(files, o.files) {
				t.Errorf("%s (%s): %q %q %q", o.name, how, m.Subject, m.From, files)
			}
			for _, want := range o.text {
				if !strings.Contains(m.Text, want) {
					t.Errorf("%s (%s): %q is missing in %q", o.name, how, want, domain.Truncate(m.Text, 300))
				}
			}
		}
		if ms[i].Key != whole.Key || ms[i].Text != whole.Text {
			t.Errorf("%s: the two ways differ: %q %q", o.name, ms[i].Text, whole.Text)
		}
	}
	for _, f := range u.Flags("INBOX") {
		if slices.Contains(f, "\\Seen") {
			t.Fatal("reading must not mark a mail as read")
		}
	}
	b, err := c.File(ms[5].UID, ms[5].Files[0], 1000)
	if err != nil || string(b) != "%PDF-" {
		t.Fatalf("%q %v", b, err)
	}
	if _, err := c.File(ms[5].UID, ms[5].Files[0], 2); !errors.Is(err, ErrTooBig) {
		t.Fatalf("%v", err)
	}
}

func TestMoveIsNeverALoss(t *testing.T) {
	for _, move := range []bool{true, false} {
		t.Run(fmt.Sprintf("MOVE %v", move), func(t *testing.T) {
			s := mailtest.New(t)
			if !move {
				s.NoMove()
			}
			u := s.User("me@x.test", "pw")
			a := u.Put("INBOX", mailtest.Mail("1", "a@x.test", "me@x.test", "one", "x"))
			u.Put("INBOX", mailtest.Mail("2", "a@x.test", "me@x.test", "two", "x"))
			c := dialTest(t, imapOf(s, "me@x.test", "pw"))
			if c.caps["MOVE"] != move {
				t.Fatal("wrong server")
			}
			if _, err := c.Open("INBOX", true); err != nil {
				t.Fatal(err)
			}
			if err := c.Move([]uint32{a}, "Archive"); !errors.Is(err, ErrNoFolder) {
				t.Fatalf("a missing folder: %v", err)
			}
			if len(u.Mails("INBOX")) != 2 || slices.Contains(slices.Concat(u.Flags("INBOX")...), "\\Deleted") {
				t.Fatal("a failed move must change nothing")
			}
			if err := c.Create("Archive"); err != nil {
				t.Fatal(err)
			}
			if err := c.Create("Archive"); err != nil {
				t.Fatalf("a folder that is there is fine: %v", err)
			}
			if err := c.Move([]uint32{a}, "Archive"); err != nil {
				t.Fatal(err)
			}
			if in, ar := u.Mails("INBOX"), u.Mails("Archive"); len(in) != 1 || len(ar) != 1 || !strings.Contains(ar[0], "Subject: one") {
				t.Fatalf("%d %d", len(in), len(ar))
			}
		})
	}
	s := mailtest.New(t)
	s.NoMove()
	u := s.User("me@x.test", "pw")
	a := u.Put("INBOX", mailtest.Mail("1", "a@x.test", "me@x.test", "one", "x"))
	u.Put("INBOX", mailtest.Mail("2", "a@x.test", "me@x.test", "two", "x"), "\\Deleted")
	c := dialTest(t, imapOf(s, "me@x.test", "pw"))
	_, _ = c.Open("INBOX", true)
	if err := c.Move([]uint32{a}, "Trash"); !errors.Is(err, ErrLeftBehind) {
		t.Fatalf("%v", err)
	}
	if len(u.Mails("INBOX")) != 2 || len(u.Mails("Trash")) != 1 {
		t.Fatal("the other mail must stay")
	}
}

func TestSignInErrors(t *testing.T) {
	s := mailtest.New(t)
	u := s.User("me@x.test", "pw")
	if _, err := Dial(t.Context(), imapOf(s, "me@x.test", "no")); !errors.Is(err, ErrSignIn) {
		t.Fatalf("%v", err)
	}
	s.Busy("Too many simultaneous connections.")
	if _, err := Dial(t.Context(), imapOf(s, "me@x.test", "pw")); !errors.Is(err, ErrBusy) || errors.Is(err, ErrSignIn) {
		t.Fatalf("a busy server is no wrong password: %v", err)
	}
	s.Busy("")
	u.SetToken("tok")
	a := imapOf(s, "me@x.test", "")
	a.Token = "tok"
	dialTest(t, a)
	a.Token = "old"
	if _, err := Dial(t.Context(), a); !errors.Is(err, ErrSignIn) {
		t.Fatalf("%v", err)
	}
	ended, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Dial(ended, imapOf(s, "me@x.test", "pw")); err == nil {
		t.Fatal("an ended context must stop it")
	}
	s.Down(true)
	if _, err := Dial(t.Context(), imapOf(s, "me@x.test", "pw")); !errors.Is(err, ErrUnreachable) {
		t.Fatalf("%v", err)
	}
	if _, err := Dial(t.Context(), Account{Address: "a@b.c", Host: "no-such-host.invalid"}); !errors.Is(err, ErrUnreachable) || !strings.Contains(err.Error(), "no server with this name") {
		t.Fatalf("%v", err)
	}
}

func TestARefusedFolderIsNotAMissingOne(t *testing.T) {
	s := mailtest.New(t)
	u := s.User("me@x.test", "pw")
	c := dialTest(t, imapOf(s, "me@x.test", "pw"))
	if _, err := c.Open("Nope", false); !errors.Is(err, ErrNoFolder) || !strings.Contains(err.Error(), `"Nope"`) {
		t.Errorf("a missing folder: %v", err)
	}
	for _, r := range [][2]string{{"UNAVAILABLE", "Please wait"}, {"INUSE", "Locked"}, {"", "Server busy, try again later"}} {
		u.Refuse("Sent", r[0], r[1])
		if _, err := c.Open("Sent", false); err == nil || errors.Is(err, ErrNoFolder) || !strings.Contains(err.Error(), r[1]) {
			t.Errorf("%q: %v", r, err)
		}
	}
	if _, err := c.Open("INBOX", false); err != nil || c.Current() != "INBOX" {
		t.Errorf("%v", err)
	}
}

func serverThatReportsCountsAfterEachAnswer(t *testing.T, folders map[string]int) Account {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		nc, err := l.Accept()
		if err != nil {
			return
		}
		defer nc.Close()
		reports := strings.Repeat("* 1 RECENT\r\n", 50)
		_, _ = io.WriteString(nc, "* OK ready\r\n")
		for in := bufio.NewScanner(nc); in.Scan(); {
			tag, cmd, _ := strings.Cut(in.Text(), " ")
			verb, rest, _ := strings.Cut(cmd, " ")
			before, result := "", "OK done"
			switch verb {
			case "CAPABILITY":
				before = "* CAPABILITY IMAP4rev1\r\n"
			case "EXAMINE":
				if n := folders[strings.Trim(rest, `"`)]; n > 0 {
					before = fmt.Sprintf("* %d EXISTS\r\n* OK [UIDVALIDITY %d] ok\r\n* OK [UIDNEXT %d] ok\r\n", n, n+100, n+200)
				} else {
					result = "NO there is no such folder"
				}
			}
			_, _ = io.WriteString(nc, before+tag+" "+result+"\r\n"+reports)
		}
	}()
	return Account{Address: "me@x.test", Password: "pw", Host: "127.0.0.1", Port: l.Addr().(*net.TCPAddr).Port, Security: "none"}
}

func TestFoldersOpenWhileTheServerReportsCounts(t *testing.T) {
	folders := map[string]int{"INBOX": 3, "Sent": 7}
	c := dialTest(t, serverThatReportsCountsAfterEachAnswer(t, folders))
	for range 3000 {
		for _, folder := range []string{"INBOX", "Missing", "Sent"} {
			st, err := c.Open(folder, false)
			n := uint32(folders[folder])
			if n == 0 {
				if !errors.Is(err, ErrNoFolder) || c.Current() != "" {
					t.Fatalf("%s: %v, open is %q", folder, err, c.Current())
				}
				continue
			}
			if want := (Status{Validity: n + 100, UIDNext: n + 200, Messages: n}); err != nil || st != want || c.Current() != folder {
				t.Fatalf("%s: %+v, %v, open is %q", folder, st, err, c.Current())
			}
		}
	}
}

func TestMailsTheServerCannotHandOver(t *testing.T) {
	s := mailtest.New(t)
	u := s.User("me@x.test", "pw")
	at := time.Date(2026, 5, 4, 10, 0, 0, 0, time.UTC)
	put := func(id string) uint32 {
		return u.PutAt("INBOX", mailtest.Mail(id, "a@x.test", "me@x.test", id, "Hello"), at, "\\Seen")
	}
	uids := []uint32{put("whole"), put("no structure"), put("no parts"), put("unreadable"), put("last")}
	u.Damage("INBOX", uids[1], mailtest.NoStructure)
	u.Damage("INBOX", uids[2], mailtest.NoParts)
	u.Damage("INBOX", uids[3], mailtest.Unreadable)
	c := dialTest(t, imapOf(s, "me@x.test", "pw"))
	if _, err := c.Open("INBOX", false); err != nil {
		t.Fatal(err)
	}
	ms, failed, err := c.Messages(uids)
	if err != nil || !slices.Equal(failed, uids[3:4]) {
		t.Fatalf("failed %v, %v", failed, err)
	}
	var got []string
	for _, m := range ms {
		got = append(got, m.Subject)
		if m.Text != "Hello" || !m.At.Equal(at) || !m.Has("\\Seen") {
			t.Errorf("%s: %q, %v, %v", m.Subject, m.Text, m.At, m.Flags)
		}
	}
	if want := []string{"whole", "no structure", "no parts", "last"}; !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
}

func TestEncryption(t *testing.T) {
	s := mailtest.New(t)
	s.User("me@x.test", "pw")
	p := s.TLS(t)
	raw := []byte("Subject: x\r\n\r\nHello\r\n")
	for _, c := range []struct {
		security   string
		imap, smtp int
	}{{domain.MailTLS, p.IMAP, p.SMTP}, {domain.MailStartTLS, p.IMAPStart, p.SMTPStart}} {
		in := Account{Address: "me@x.test", Password: "pw", Host: s.Host, Port: c.imap, Security: c.security, roots: p.Roots}
		out := in
		out.Port = c.smtp
		dialTest(t, in)
		if err := Send(t.Context(), out, "me@x.test", []string{"a@x.test"}, raw); err != nil {
			t.Errorf("%s: %v", c.security, err)
		}
		in.roots, out.roots = nil, nil
		before := s.Logins()
		if _, err := Dial(t.Context(), in); !errors.Is(err, ErrUnreachable) || !strings.Contains(err.Error(), "certificate is not valid") || s.Logins() != before {
			t.Errorf("%s: %v", c.security, err)
		}
		if err := CheckSMTP(t.Context(), out); !errors.Is(err, ErrUnreachable) || !strings.Contains(err.Error(), "certificate is not valid") {
			t.Errorf("%s: %v", c.security, err)
		}
	}
	if len(s.Got()) != 2 {
		t.Errorf("%d mails were sent", len(s.Got()))
	}
	plain := mailtest.New(t)
	in, out := imapOf(plain, "me@x.test", "pw"), smtpOf(plain, "me@x.test", "pw")
	in.Security, out.Security = domain.MailStartTLS, domain.MailStartTLS
	if _, err := Dial(t.Context(), in); !errors.Is(err, ErrUnreachable) || !strings.Contains(err.Error(), "no encryption") || plain.Logins() != 0 {
		t.Errorf("%v", err)
	}
	if err := CheckSMTP(t.Context(), out); !errors.Is(err, ErrUnreachable) || !strings.Contains(err.Error(), "no encryption") {
		t.Errorf("%v", err)
	}
}

func TestIdleTellsNews(t *testing.T) {
	s := mailtest.New(t)
	u := s.User("me@x.test", "pw")
	c := dialTest(t, imapOf(s, "me@x.test", "pw"))
	if _, err := c.Open("INBOX", false); err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(50*time.Millisecond, func() { u.Put("INBOX", mailtest.Mail("1", "a@x.test", "me@x.test", "one", "x")) })
	start := time.Now()
	if err := c.Idle(nil); err != nil || time.Since(start) > 5*time.Second {
		t.Fatalf("%v after %v", err, time.Since(start))
	}
	if st, err := c.Open("INBOX", false); err != nil || st.Messages != 1 {
		t.Fatalf("%+v %v", st, err)
	}
	stop := make(chan struct{})
	close(stop)
	if err := c.Idle(stop); err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(50*time.Millisecond, s.Break)
	if err := c.Idle(nil); !errors.Is(err, ErrUnreachable) {
		t.Fatalf("%v", err)
	}
}

func TestSending(t *testing.T) {
	s := mailtest.New(t)
	s.User("me@x.test", "pw")
	raw, err := Compose(Outgoing{From: mail.Address{Name: "Jörg Ü", Address: "me@x.test"}, To: []string{"a@x.test"}, Cc: []string{"b@bücher.test"}, Subject: "Größe\r\nBcc: evil@x.test",
		Text: "Hallo Ümit,\n\n.\nein Punkt allein\n" + strings.Repeat("lang ", 60), MessageID: "id@x.test", InReplyTo: "p@x.test", Refs: []string{"o@x.test", "p@x.test"}, Date: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	if err := Send(t.Context(), smtpOf(s, "me@x.test", "pw"), "me@x.test", []string{"a@x.test", "b@bücher.test"}, raw); err != nil {
		t.Fatal(err)
	}
	got := s.Got()
	if len(got) != 1 || got[0].From != "me@x.test" || !slices.Equal(got[0].To, []string{"a@x.test", "b@xn--bcher-kva.test"}) {
		t.Fatalf("%+v", got)
	}
	m := ParseMessage(got[0].Raw)
	if m.Subject != "Größe Bcc: evil@x.test" || !strings.Contains(m.Text, "\n.\nein Punkt allein\nlang lang") || !slices.Equal(m.From, []string{"Jörg Ü <me@x.test>"}) ||
		m.MessageID != "id@x.test" || m.InReplyTo != "p@x.test" || len(m.Refs) != 2 || strings.Contains(string(raw), "\r\nBcc:") {
		t.Fatalf("%+v\n%s", m, raw)
	}

	try := func(mode string, to ...string) error {
		s.SMTP(mode)
		defer s.SMTP(mailtest.Works)
		return Send(t.Context(), smtpOf(s, "me@x.test", "pw"), "me@x.test", to, raw)
	}
	var no *RefusedError
	for mode, want := range map[string]error{mailtest.LostBeforeDot: ErrMaybeSent, mailtest.LostAfterDot: ErrMaybeSent, mailtest.VanishAfterDot: ErrMaybeSent, mailtest.NoSubmission: ErrSignIn} {
		if err := try(mode, "a@x.test"); !errors.Is(err, want) {
			t.Errorf("%s: %v", mode, err)
		}
	}
	if err := try(mailtest.RejectData, "a@x.test"); !errors.As(err, &no) || no.Info == "" {
		t.Errorf("%v", err)
	}
	before := len(s.Got())
	s.Refuse("b@x.test")
	if err := try(mailtest.Works, "a@x.test", "b@x.test"); !errors.As(err, &no) || no.Recipient != "b@x.test" || len(s.Got()) != before {
		t.Errorf("one refused recipient must stop the whole mail: %v", err)
	}
	if err := try(mailtest.Works, "jörg@x.test"); err == nil {
		t.Error("letters in front of the @ must be refused")
	}
	if err := CheckSMTP(t.Context(), smtpOf(s, "me@x.test", "no")); !errors.Is(err, ErrSignIn) {
		t.Errorf("%v", err)
	}
	if err := CheckSMTP(t.Context(), smtpOf(s, "me@x.test", "pw")); err != nil {
		t.Error(err)
	}
}

type trip func(*http.Request) (*http.Response, error)

func (f trip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestFindServers(t *testing.T) {
	none := errors.New("no")
	mk := func() *Finder {
		return &Finder{
			MX:    func(context.Context, string) ([]*net.MX, error) { return nil, none },
			SRV:   func(context.Context, string, string, string) (string, []*net.SRV, error) { return "", nil, none },
			HTTP:  &http.Client{Transport: trip(func(*http.Request) (*http.Response, error) { return nil, none })},
			Probe: func(context.Context, domain.MailServer) bool { return false },
		}
	}
	ctx := t.Context()
	if s := mk().Find(ctx, "Anna@iCloud.com"); s.Provider.Name != "iCloud Mail" || s.SMTP != startAt("smtp.mail.me.com") || s.IMAP.Port != 993 || s.From != "provider" {
		t.Errorf("%+v", s)
	}
	f := mk()
	f.MX = func(context.Context, string) ([]*net.MX, error) {
		return []*net.MX{{Host: "firma-test.mail.protection.outlook.com."}}, nil
	}
	if s := f.Find(ctx, "a@firma.test"); s.Provider.Auth != "microsoft" || s.From != "domain" || s.SMTP.Host != "smtp.office365.com" {
		t.Errorf("%+v", s)
	}
	f = mk()
	var asked []string
	f.HTTP = &http.Client{Transport: trip(func(r *http.Request) (*http.Response, error) {
		asked = append(asked, r.URL.String())
		if r.URL.Host != "autoconfig.firma.test" {
			return nil, none
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`<?xml version="1.0"?><clientConfig version="1.1"><emailProvider id="firma.test"><displayName>Firma Mail</displayName>
<incomingServer type="pop3"><hostname>pop.firma.test</hostname><port>995</port><socketType>SSL</socketType></incomingServer>
<incomingServer type="imap"><hostname>plain.firma.test</hostname><port>143</port><socketType>plain</socketType></incomingServer>
<incomingServer type="imap"><hostname>mail.firma.test</hostname><port>993</port><socketType>SSL</socketType><username>%EMAILLOCALPART%</username></incomingServer>
<outgoingServer type="smtp"><hostname>mail.firma.test</hostname><port>587</port><socketType>STARTTLS</socketType></outgoingServer></emailProvider></clientConfig>`))}, nil
	})}
	if s := f.Find(ctx, "anna@firma.test"); s.IMAP != (domain.MailServer{Host: "mail.firma.test", Port: 993, Security: "tls"}) || s.SMTP != startAt("mail.firma.test") || s.User != "anna" || s.Provider.Name != "Firma Mail" {
		t.Errorf("%+v", s)
	}
	for _, u := range asked {
		if !strings.HasPrefix(u, "https://") || strings.Contains(u, "anna") {
			t.Errorf("asked %s", u)
		}
	}
	f = mk()
	f.SRV = func(_ context.Context, service, _, _ string) (string, []*net.SRV, error) {
		switch service {
		case "imaps":
			return "", []*net.SRV{{Target: "IMAP.host.test.", Port: 993}}, nil
		case "submission":
			return "", []*net.SRV{{Target: "smtp.host.test.", Port: 587}}, nil
		}
		return "", nil, none
	}
	if s := f.Find(ctx, "a@firma.test"); s.IMAP.Host != "imap.host.test" || s.SMTP != startAt("smtp.host.test") || s.From != "domain" {
		t.Errorf("%+v", s)
	}
	f = mk()
	f.MX = func(context.Context, string) ([]*net.MX, error) { return []*net.MX{{Host: "w01.hoster.test."}}, nil }
	f.Probe = func(_ context.Context, s domain.MailServer) bool {
		return s.Host == "w01.hoster.test" && (s.Port == 993 || s.Port == 587) || s.Host == "firma.test"
	}
	if s := f.Find(ctx, "a@firma.test"); s.IMAP.Host != "w01.hoster.test" || s.SMTP.Host != "firma.test" || s.From != "probe" {
		t.Errorf("%+v", s)
	}
	if s := mk().Find(ctx, "a@firma.test"); s.From != "" || s.IMAP.Host != "imap.firma.test" || s.SMTP.Host != "smtp.firma.test" {
		t.Errorf("%+v", s)
	}
}

func TestAProbeAsksForTheEncryption(t *testing.T) {
	s := mailtest.New(t)
	p := s.TLS(t)
	for name, c := range map[string]struct {
		server domain.MailServer
		roots  *x509.CertPool
		want   bool
	}{
		"TLS":                         {domain.MailServer{Host: s.Host, Port: p.IMAP, Security: domain.MailTLS}, p.Roots, true},
		"STARTTLS":                    {domain.MailServer{Host: s.Host, Port: p.SMTPStart, Security: domain.MailStartTLS}, p.Roots, true},
		"TLS, wrong certificate":      {domain.MailServer{Host: s.Host, Port: p.IMAP, Security: domain.MailTLS}, nil, false},
		"STARTTLS, wrong certificate": {domain.MailServer{Host: s.Host, Port: p.SMTPStart, Security: domain.MailStartTLS}, nil, false},
		"STARTTLS, no mail server":    {domain.MailServer{Host: s.Host, Port: p.IMAPStart, Security: domain.MailStartTLS}, p.Roots, false},
	} {
		if got := answers(t.Context(), c.server, c.roots); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}
