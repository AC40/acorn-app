package mailbox

import (
	"slices"
	"strings"
	"testing"

	"acorn/internal/appevents"
)

func TestEventOfAMail(t *testing.T) {
	event := func(raw []byte) appevents.Mail { return ParseMessage(raw).Event("") }
	m := event([]byte(strings.ReplaceAll(`From: =?iso-8859-1?q?J=F6rg?= <j@firma.de>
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
	cut := event([]byte("Subject: Long\r\nContent-Type: multipart/mixed; boundary=B\r\n\r\n--B\r\nContent-Type: text/plain\r\n\r\nThe start"))
	if cut.Subject != "Long" || cut.Text != "The start" {
		t.Fatalf("cut %+v", cut)
	}
	if b := event([]byte("no mail at all")); b.Text == "" {
		t.Fatalf("broken %+v", b)
	}
}

func TestForged(t *testing.T) {
	for _, c := range []struct {
		name, header string
		want         bool
	}{
		{"real failure", "mx.home.example; spf=fail; dmarc=fail (p=REJECT) header.from=bank.example", true},
		// The address is not proven, whatever the owner of the domain asks for:
		// a forger can use such a domain as well. The warning says so.
		{"mailing list, the owner asks for no action", "mx.google.com; dkim=fail; spf=pass smtp.mailfrom=list.example; dmarc=fail (p=NONE sp=NONE dis=NONE) header.from=post.example", true},
		{"list, but the server trusts the ARC chain", "mx.google.com; arc=pass (i=1 dmarc=fail fromdomain=post.example); dmarc=pass (p=QUARANTINE dis=NONE) header.from=post.example", false},
	} {
		m := parseHeader([]byte("From: Lena <lena@post.example>\r\nAuthentication-Results: " + c.header + "\r\nSubject: x\r\n\r\n"))
		if m.Forged != c.want {
			t.Errorf("%s: forged=%v, want %v", c.name, m.Forged, c.want)
		}
	}
}

// The address that a mail was delivered to is not always in To: a list, an
// alias or a server on the way puts it into another line.
func TestDeliveredTo(t *testing.T) {
	m := ParseMessage([]byte("To: list@x.test\r\nDelivered-To: a@x.test\r\nOriginal-Recipient: rfc822; b@x.test\r\n\r\nHi"))
	if !slices.Equal(m.Delivered, []string{"a@x.test", "b@x.test"}) {
		t.Fatalf("delivered to %q", m.Delivered)
	}
}
