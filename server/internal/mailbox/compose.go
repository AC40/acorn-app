package mailbox

import (
	"bytes"
	"crypto/rand"
	"fmt"
	"io"
	"mime"
	"strings"
	"time"

	"github.com/emersion/go-message/mail"
	"golang.org/x/net/idna"
)

// Outgoing is a mail to send or to keep as a draft.
type Outgoing struct {
	From   mail.Address
	To, Cc []string // plain addresses
	// Bcc is written into the mail for everybody who gets it to read. So it is
	// only for a draft and for the copy in the sent folder.
	Bcc       []string
	ReplyTo   string // where answers go, "" = to the sender
	Subject   string
	Text      string
	MessageID string // without the brackets
	InReplyTo string
	Refs      []string
	Date      time.Time
	Files     []Attachment
}

// Attachment is a file in an outgoing mail.
type Attachment struct {
	Name, Type string
	Data       []byte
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

// Compose writes the mail as it goes over the wire: plain text and the files,
// nothing the caller did not give.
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
	if err := list("Bcc", o.Bcc); err != nil {
		return nil, err
	}
	if o.ReplyTo != "" {
		if err := list("Reply-To", []string{o.ReplyTo}); err != nil {
			return nil, err
		}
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
	text := strings.ReplaceAll(strings.ReplaceAll(o.Text, "\r\n", "\n"), "\r", "\n")
	text = strings.ReplaceAll(strings.TrimRight(text, "\n")+"\n", "\n", "\r\n")
	write := func(w io.WriteCloser, err error, data []byte) error {
		if err != nil {
			return err
		}
		if _, err := w.Write(data); err != nil {
			return err
		}
		return w.Close()
	}
	var buf bytes.Buffer
	if len(o.Files) == 0 {
		h.SetContentType("text/plain", map[string]string{"charset": "utf-8"})
		h.Set("Content-Transfer-Encoding", "quoted-printable")
		w, err := mail.CreateSingleInlineWriter(&buf, h)
		if err := write(w, err, []byte(text)); err != nil {
			return nil, err
		}
		return buf.Bytes(), nil
	}
	mw, err := mail.CreateWriter(&buf, h)
	if err != nil {
		return nil, err
	}
	var part mail.InlineHeader
	part.SetContentType("text/plain", map[string]string{"charset": "utf-8"})
	part.Set("Content-Transfer-Encoding", "quoted-printable")
	w, err := mw.CreateSingleInline(part)
	if err := write(w, err, []byte(text)); err != nil {
		return nil, err
	}
	for _, f := range o.Files {
		kind := f.Type
		// A mail in a mail may not be base64 (RFC 2046), and a type that no
		// one can read would spoil the mail.
		if t, _, err := mime.ParseMediaType(kind); err != nil || strings.HasPrefix(t, "message/") || strings.HasPrefix(t, "multipart/") {
			kind = "application/octet-stream"
		}
		var fh mail.AttachmentHeader
		fh.SetContentType(kind, nil)
		fh.SetFilename(f.Name)
		w, err := mw.CreateAttachment(fh)
		if err := write(w, err, f.Data); err != nil {
			return nil, err
		}
	}
	if err := mw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
