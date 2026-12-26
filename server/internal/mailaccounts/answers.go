package mailaccounts

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"acorn/internal/domain"
)

type fileRow struct {
	Number int    `json:"number"`
	Name   string `json:"name"`
	Type   string `json:"type,omitempty"`
	KB     int    `json:"kb"`
}

type mailRow struct {
	ID      string   `json:"id"`
	Account string   `json:"account,omitempty"`
	Folder  string   `json:"folder,omitempty"`
	Date    string   `json:"date"`
	From    []string `json:"from"`
	To      []string `json:"to,omitempty"`
	Cc      []string `json:"cc,omitempty"`
	Bcc     []string `json:"bcc,omitempty"`
	ReplyTo []string `json:"replyTo,omitempty"`
	Subject string   `json:"subject"`
	// Draft: the bot can have written it (approvals/evidence/links.go).
	Draft       bool      `json:"draft,omitempty"`
	Unread      bool      `json:"unread,omitempty"`
	Flagged     bool      `json:"flagged,omitempty"`
	Answered    bool      `json:"answered,omitempty"`
	Attachments []fileRow `json:"attachments,omitempty"`
	Text        string    `json:"text,omitempty"`
	NextOffset  int       `json:"nextOffset,omitempty"`
	Note        string    `json:"note,omitempty"`
}

func attachments(m storedMail) (out []fileRow) {
	for i, f := range m.Files {
		if !f.Inline {
			size := f.Size
			if strings.EqualFold(f.Encoding, "base64") {
				size = size * 3 / 4
			}
			out = append(out, fileRow{Number: i + 1, Name: f.Name, Type: f.Type, KB: (size + 1023) / 1024})
		}
	}
	return out
}

func row(m storedMail, address string, loc *time.Location) mailRow {
	r := mailRow{ID: m.ID, Account: address, Date: m.At.In(loc).Format("2006-01-02 15:04"), From: m.From, To: firstFew(m.To, 5), Subject: m.Subject,
		Draft: draftOf(m), Unread: m.Unread, Flagged: m.Flagged, Answered: m.Answered, Attachments: attachments(m)}
	if len(m.Places) > 0 {
		r.Folder = m.Places[0].Folder
	}
	return r
}

func firstFew(l []string, n int) []string {
	if len(l) <= n {
		return l
	}
	return append(slices.Clone(l[:n]), fmt.Sprintf("and %d more", len(l)-n))
}

// snippet is the part of a text around the first word that was looked for.
func snippet(text, words string) string {
	const size = 220
	rs := []rune(strings.Join(strings.Fields(text), " "))
	if len(rs) <= size {
		return string(rs)
	}
	low := strings.ToLower(string(rs))
	at := -1
	for _, w := range strings.Fields(strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return r
		}
		return ' '
	}, strings.ToLower(words))) {
		if i := strings.Index(low, w); i >= 0 && (at < 0 || i < at) {
			at = i
		}
	}
	from := 0
	if at > 0 {
		from = max(0, min(utf8.RuneCountInString(low[:at])-60, len(rs)-size))
	}
	out := string(rs[from:min(from+size, len(rs))]) + "…"
	if from > 0 {
		out = "…" + out
	}
	return out
}

func oneLine(s string) string {
	return strings.Join(strings.FieldsFunc(s, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }), " ")
}

func addressesOf(l []domain.MailAccount) map[string]string {
	m := map[string]string{}
	for _, a := range l {
		m[a.ID] = a.Address
	}
	return m
}

// freshness says what a bot must know about an account whose copy is not up
// to date, "" when it is.
func (s *Service) freshness(ctx context.Context, a domain.MailAccount) string {
	st := s.status(a.ID)
	cs := s.copy.state(ctx, a.ID)
	last := ""
	if !cs.Checked.IsZero() {
		last = " What is here is from " + cs.Checked.In(s.location(ctx)).Format("2006-01-02 15:04") + "."
	}
	switch {
	case st.State == StateSignIn:
		return a.Address + ": the user has to sign in again in Settings › Connections, new mail does not come in." + last
	case st.State == StateOffline:
		return a.Address + ": the mail server cannot be reached right now." + last
	case !cs.Complete && st.Total > 0:
		return fmt.Sprintf("%s: the first copy is still being made (%d of %d mails), so older mail can be missing.", a.Address, st.Done, st.Total)
	case !cs.Complete:
		return a.Address + ": the first copy is still being made, so mail can be missing."
	}
	return ""
}

func (s *Service) status(id string) Status {
	if w := s.worker(id); w != nil {
		return w.state()
	}
	return Status{State: StateConnecting}
}
