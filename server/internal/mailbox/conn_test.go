package mailbox

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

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

// odd are mails as they really come, each with what must be read of it.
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
	// A file comes back as it was put in.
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
			if c.Has("MOVE") != move {
				t.Fatal("wrong server")
			}
			if _, err := c.Open("INBOX", true); err != nil {
				t.Fatal(err)
			}
			if err := c.Move([]uint32{a}, "Archive"); !errors.Is(err, ErrNoFolder) && err == nil {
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
	// Another program marked a mail as deleted; a plain EXPUNGE would take it.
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
	s.Down(true)
	if _, err := Dial(t.Context(), imapOf(s, "me@x.test", "pw")); !errors.Is(err, ErrUnreachable) {
		t.Fatalf("%v", err)
	}
	if _, err := Dial(t.Context(), Account{Address: "a@b.c", Host: "no-such-host.invalid"}); !errors.Is(err, ErrUnreachable) || !strings.Contains(err.Error(), "no server with this name") {
		t.Fatalf("%v", err)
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
	raw, err := Compose(Outgoing{From: *mustAddr("me@x.test", "Jörg Ü"), To: []string{"a@x.test"}, Cc: []string{"b@bücher.test"}, Subject: "Größe\r\nBcc: evil@x.test",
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
	// A short mail goes out in one piece with its end, so a break there is
	// treated as "maybe sent", too: rather one question too many.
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

func mustAddr(a, name string) *netAddr { return &netAddr{Name: name, Address: a} }

// --- finding servers ---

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
		return &http.Response{StatusCode: 200, Body: nopBody(`<?xml version="1.0"?><clientConfig version="1.1"><emailProvider id="firma.test"><displayName>Firma Mail</displayName>
<incomingServer type="pop3"><hostname>pop.firma.test</hostname><port>995</port><socketType>SSL</socketType></incomingServer>
<incomingServer type="imap"><hostname>plain.firma.test</hostname><port>143</port><socketType>plain</socketType></incomingServer>
<incomingServer type="imap"><hostname>mail.firma.test</hostname><port>993</port><socketType>SSL</socketType><username>%EMAILLOCALPART%</username></incomingServer>
<outgoingServer type="smtp"><hostname>mail.firma.test</hostname><port>587</port><socketType>STARTTLS</socketType></outgoingServer></emailProvider></clientConfig>`)}, nil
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

// TestRealServers runs against Dovecot and Exim on this machine; see
// ACORN_TEST_MAIL_CA. Nothing leaves the machine.
func TestRealServers(t *testing.T) {
	ca := os.Getenv("ACORN_TEST_MAIL_CA")
	if ca == "" {
		t.Skip("no local mail servers")
	}
	pem, err := os.ReadFile(ca)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(pem)
	TLSConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	defer func() { TLSConfig = nil }()
	anna := Account{Address: "anna@mail.test", Password: "secret-anna", Host: "127.0.0.1", Port: 10993, Security: "tls"}
	start143 := anna
	start143.Port, start143.Security = 10143, "starttls"
	c := dialTest(t, start143)
	c.Close()
	c = dialTest(t, anna)
	fs, err := c.Folders()
	if err != nil || fs[0].Role != RoleInbox || !slices.ContainsFunc(fs, func(f Folder) bool { return f.Role == RoleSent }) {
		t.Fatalf("%+v %v", fs, err)
	}
	box := fmt.Sprintf("Prüfung %d", time.Now().UnixNano())
	if err := c.Create(box); err != nil {
		t.Fatal(err)
	}
	var want []Message
	for _, o := range odd {
		raw := []byte(strings.ReplaceAll(o.raw, "\n", "\r\n"))
		if uid, err := c.Append(box, nil, time.Now(), raw); err != nil || uid == 0 {
			t.Fatal(uid, err)
		}
		want = append(want, ParseMessage(raw))
	}
	if _, err := c.Open(box, true); err != nil {
		t.Fatal(err)
	}
	ids, err := c.Search(newCrit())
	if err != nil || len(ids) != len(odd) {
		t.Fatal(ids, err)
	}
	ms, failed, err := c.Messages(ids)
	if err != nil || len(failed) > 0 || len(ms) != len(odd) {
		t.Fatal(len(ms), failed, err)
	}
	for i, m := range ms {
		w := want[i]
		var names, wnames []string
		for _, f := range m.Files {
			names = append(names, f.Path+f.Name)
		}
		for _, f := range w.Files {
			wnames = append(wnames, f.Path+f.Name)
		}
		if m.Text != w.Text || m.Subject != w.Subject || !reflect.DeepEqual(names, wnames) || m.Key != w.Key {
			t.Errorf("%s: %q %q, %q %q, %q %q", odd[i].name, m.Text, w.Text, m.Subject, w.Subject, names, wnames)
		}
	}
	if b, err := c.File(ms[5].UID, ms[5].Files[0], 1000); err != nil || string(b) != "%PDF-" {
		t.Errorf("%q %v", b, err)
	}
	if err := c.Move(ids[:1], "Trash"); err != nil {
		t.Error(err)
	}
	c.caps["MOVE"] = false
	if err := c.Move(ids[1:2], "Trash"); err != nil {
		t.Error(err)
	}
	c.caps["UIDPLUS"] = false
	if err := c.Move(ids[2:3], "Trash"); err != nil {
		t.Error(err)
	}
	if left, err := c.Search(newCrit()); err != nil || len(left) != len(odd)-3 {
		t.Error(left, err)
	}
	raw, _ := Compose(Outgoing{From: *mustAddr("anna@mail.test", "Anna"), To: []string{"work@mail.test"}, Subject: "Größe", Text: "Hallo\n.\nEnde", MessageID: NewMessageID("anna@mail.test"), Date: time.Now()})
	for _, a := range []Account{{Address: anna.Address, Password: anna.Password, Host: "127.0.0.1", Port: 10465, Security: "tls"}, {Address: anna.Address, Password: anna.Password, Host: "127.0.0.1", Port: 10587, Security: "starttls"}} {
		if err := Send(t.Context(), a, "anna@mail.test", []string{"work@mail.test"}, raw); err != nil {
			t.Error(err)
		}
	}
	var no *RefusedError
	if err := Send(t.Context(), Account{Address: anna.Address, Password: anna.Password, Host: "127.0.0.1", Port: 10465, Security: "tls"}, "anna@mail.test", []string{"work@mail.test", "nobody@elsewhere.test"}, raw); !errors.As(err, &no) || no.Recipient != "nobody@elsewhere.test" {
		t.Error(err)
	}
	bad := anna
	bad.Password = "x"
	if _, err := Dial(t.Context(), bad); !errors.Is(err, ErrSignIn) {
		t.Error(err)
	}
}
