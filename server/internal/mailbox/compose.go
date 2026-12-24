package mailbox

import (
	"bytes"
	"crypto/rand"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/emersion/go-message/mail"
	"golang.org/x/net/idna"
)

// Outgoing is a mail to send or to keep as a draft.
type Outgoing struct {
	From      mail.Address
	To, Cc    []string // plain addresses
	Subject   string
	Text      string
	MessageID string // without the brackets
	InReplyTo string
	Refs      []string
	Date      time.Time
}

// NewMessageID makes a fresh id in the domain of the sender.
func NewMessageID(from string) string {
	_, domain, _ := strings.Cut(from, "@")
	if d, err := idna.Lookup.ToASCII(domain); err == nil && d != "" {
		domain = d
	} else {
		domain = "localhost"
	}
	var b [16]byte
	_, _ = rand.Read(b[:])
	return fmt.Sprintf("%x@%s", b, domain)
}

// Compose writes the mail as it goes over the wire: plain text, nothing the
// caller did not give.
func Compose(o Outgoing) ([]byte, error) {
	var h mail.Header
	h.SetDate(o.Date)
	h.SetAddressList("From", []*mail.Address{&o.From})
	list := func(key string, addrs []string) error {
		if len(addrs) == 0 {
			return nil
		}
		var l []*mail.Address
		for _, a := range addrs {
			a, err := EnvelopeAddress(a)
			if err != nil {
				return err
			}
			l = append(l, &mail.Address{Address: a})
		}
		h.SetAddressList(key, l)
		return nil
	}
	if err := list("To", o.To); err != nil {
		return nil, err
	}
	if err := list("Cc", o.Cc); err != nil {
		return nil, err
	}
	h.SetSubject(strings.Join(strings.FieldsFunc(o.Subject, func(r rune) bool { return r < ' ' || r == 0x7f }), " "))
	h.SetMessageID(o.MessageID)
	if o.InReplyTo != "" {
		h.SetMsgIDList("In-Reply-To", []string{o.InReplyTo})
	}
	if len(o.Refs) > 0 {
		h.SetMsgIDList("References", o.Refs)
	}
	h.Set("MIME-Version", "1.0")
	h.SetContentType("text/plain", map[string]string{"charset": "utf-8"})
	h.Set("Content-Transfer-Encoding", "quoted-printable")
	var buf bytes.Buffer
	w, err := mail.CreateSingleInlineWriter(&buf, h)
	if err != nil {
		return nil, err
	}
	text := strings.ReplaceAll(strings.ReplaceAll(o.Text, "\r\n", "\n"), "\r", "\n")
	if _, err := io.WriteString(w, strings.ReplaceAll(strings.TrimRight(text, "\n")+"\n", "\n", "\r\n")); err != nil {
		return nil, err
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
