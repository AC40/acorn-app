package appevents

import (
	"net/mail"
	"strings"
	"time"
)

// Mail is a mail as a mailbox gives it.
type Mail struct {
	// ID is the Message-Id, or another name that stays the same.
	ID      string
	From    string // "Anna <anna@example.com>"
	To, Cc  []string
	Subject string
	Folder  string
	At      time.Time
	Text    string
	// Attachments are the names of the files in the mail.
	Attachments []string
	// Forged: the mail server says that the sender address is not true.
	Forged bool
}

// Event makes the event for a new mail. "from" and "to" can be compared with
// the address, the name or the domain ("example.com").
func (m Mail) Event() Event {
	people := func(list ...string) (out []string) {
		for _, p := range list {
			a, err := mail.ParseAddress(p)
			if err != nil {
				out = append(out, strings.TrimSpace(p))
				continue
			}
			out = append(out, a.Address)
			if _, domain, ok := strings.Cut(a.Address, "@"); ok {
				out = append(out, domain)
			}
			if a.Name != "" {
				out = append(out, a.Name)
			}
		}
		return out
	}
	title := strings.TrimSpace(m.Subject)
	if title == "" {
		title = "(no subject)"
	}
	text := m.Text
	if len(m.Attachments) > 0 {
		text = strings.TrimSpace(text + "\n\nAttachments: " + strings.Join(m.Attachments, ", "))
	}
	return Event{Source: Email, Forged: m.Forged, Name: "message.received", Key: "mail:" + m.ID, At: m.At, Title: title, Actor: m.From, Text: text,
		Fields: map[string][]string{"from": people(m.From), "to": people(append(append([]string{}, m.To...), m.Cc...)...),
			"subject": {m.Subject}, "folder": {m.Folder}}}
}
