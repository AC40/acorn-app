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
	From    string   `json:"from"`
	To      []string `json:"to"`
	Cc      []string `json:"cc,omitempty"`
	Subject string   `json:"subject"`
	Text    string   `json:"text"`
}

// Recipients is the approval subject of a mail: every address, sorted.
func (m Email) Recipients() string {
	all := append(append([]string(nil), m.To...), m.Cc...)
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
	// A subject is one header line: a line break in it could add headers.
	m.To, m.Cc, m.Subject, m.Text = to, cc, oneLine(e.Subject), e.Text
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
