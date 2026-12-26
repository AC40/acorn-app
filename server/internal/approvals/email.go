package approvals

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/mail"
	"slices"
	"sort"
	"strings"

	"acorn/internal/domain"
)

// ErrBadEdit wraps what is wrong with an edited email.
var ErrBadEdit = errors.New("the edited email is not valid")

// Email is an outgoing mail as it stands on an approval card.
type Email struct {
	From string   `json:"from"`
	To   []string `json:"to"`
	Cc   []string `json:"cc,omitempty"`
	// Bcc get the mail too, and nobody else sees that.
	Bcc []string `json:"bcc,omitempty"`
	// ReplyTo is where answers go when it is not the sender.
	ReplyTo string      `json:"replyTo,omitempty"`
	Subject string      `json:"subject"`
	Text    string      `json:"text"`
	Files   []EmailFile `json:"files,omitempty"`
}

// EmailFile is a file that goes out with a mail: a copy, made before the user
// was asked, so that they open and allow the very bytes that are sent.
type EmailFile struct {
	domain.AttachmentRef
	SHA256 string `json:"sha256"`
}

// FilesText names files with their sizes.
func FilesText(l []EmailFile) string {
	names := make([]string, len(l))
	for i, f := range l {
		names[i] = fmt.Sprintf("%s (%s)", f.Name, domain.SizeText(f.Size))
	}
	return strings.Join(names, ", ")
}

// Everybody is every address the mail goes to.
func (m Email) Everybody() []string { return slices.Concat(m.To, m.Cc, m.Bcc) }

// Recipients is the approval subject of a mail: every address, sorted.
func (m Email) Recipients() string {
	all := m.Everybody()
	sort.Strings(all)
	return strings.Join(all, ", ")
}

// CleanAddresses reads addresses ("Ada <ada@x.org>", several with commas)
// into plain, lowercase, distinct ones.
func CleanAddresses(in []string) ([]string, error) {
	var out []string
	for _, v := range in {
		for _, part := range strings.Split(v, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			a, err := mail.ParseAddress(part)
			if err != nil {
				return nil, fmt.Errorf("%q is not an email address", part)
			}
			addr := strings.ToLower(a.Address)
			if !slices.Contains(out, addr) {
				out = append(out, addr)
			}
		}
	}
	return out, nil
}

// EmailEdit is what the user changed on the card. The sender is not theirs
// to change here: it belongs to the channel.
type EmailEdit struct {
	To      []string `json:"to"`
	Cc      []string `json:"cc"`
	Subject string   `json:"subject"`
	Text    string   `json:"text"`
	// Bcc and Files are nil when the app does not know them; they stay as they
	// are then. Files are the ids of those to keep: a file can be taken off,
	// not added.
	Bcc   *[]string `json:"bcc"`
	Files *[]string `json:"files"`
}

// applyEmailEdit checks an edit and returns the mail as it will go out and
// what is different. No changes returns nil for both.
func applyEmailEdit(input json.RawMessage, e EmailEdit) (json.RawMessage, []domain.ApprovalChange, error) {
	var m Email
	if err := json.Unmarshal(input, &m); err != nil {
		return nil, nil, err
	}
	was := m
	bad := func(format string, a ...any) error {
		return fmt.Errorf("%w: %s", ErrBadEdit, fmt.Sprintf(format, a...))
	}
	to, err := CleanAddresses(e.To)
	if err != nil {
		return nil, nil, bad("%v", err)
	}
	cc, err := CleanAddresses(e.Cc)
	if err != nil {
		return nil, nil, bad("%v", err)
	}
	cc = slices.DeleteFunc(cc, func(a string) bool { return slices.Contains(to, a) })
	if len(to) == 0 {
		return nil, nil, bad("the email needs a recipient")
	}
	bcc := m.Bcc
	if e.Bcc != nil {
		if len(m.Bcc) == 0 && len(*e.Bcc) > 0 { // not every way out knows Bcc
			return nil, nil, bad("this email cannot get Bcc addresses")
		}
		if bcc, err = CleanAddresses(*e.Bcc); err != nil {
			return nil, nil, bad("%v", err)
		}
	}
	bcc = slices.DeleteFunc(slices.Clone(bcc), func(a string) bool { return slices.Contains(to, a) || slices.Contains(cc, a) })
	files := m.Files
	if e.Files != nil {
		files = nil
		for _, f := range m.Files {
			if slices.Contains(*e.Files, f.ID) {
				files = append(files, f)
			}
		}
		for _, id := range *e.Files {
			if !slices.ContainsFunc(m.Files, func(f EmailFile) bool { return f.ID == id }) {
				return nil, nil, bad("a file is not part of this email")
			}
		}
	}
	// A subject is one header line: a line break in it could add headers.
	m.To, m.Cc, m.Bcc, m.Subject, m.Text, m.Files = to, cc, bcc, oneLine(e.Subject), e.Text, files
	if m.Subject == "" || strings.TrimSpace(m.Text) == "" {
		return nil, nil, bad("the email needs a subject and a text")
	}
	var ch []domain.ApprovalChange
	diff := func(label, a, b string) {
		if a != b {
			ch = append(ch, domain.ApprovalChange{Label: label, Before: a, After: b})
		}
	}
	diff("To", strings.Join(was.To, ", "), strings.Join(m.To, ", "))
	diff("Cc", strings.Join(was.Cc, ", "), strings.Join(m.Cc, ", "))
	diff("Bcc", strings.Join(was.Bcc, ", "), strings.Join(m.Bcc, ", "))
	if len(was.Files) != len(m.Files) {
		ch = append(ch, domain.ApprovalChange{Label: "Files", Before: FilesText(was.Files), After: FilesText(m.Files)})
	}
	diff("Subject", was.Subject, m.Subject)
	diff("Text", was.Text, m.Text)
	if len(ch) == 0 {
		return nil, nil, nil
	}
	return domain.MustJSON(m), ch, nil
}

// EditsText tells the bot what the user changed before allowing.
func EditsText(ch []domain.ApprovalChange) string {
	var b strings.Builder
	for _, c := range ch {
		if c.Label == "Text" {
			fmt.Fprintf(&b, "\nThe text that went out:\n%s\n", c.After)
			continue
		}
		fmt.Fprintf(&b, "\n%s: %q instead of %q.", c.Label, c.After, c.Before)
	}
	return strings.TrimSpace(b.String())
}
