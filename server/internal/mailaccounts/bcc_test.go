package mailaccounts

import (
	"strings"
	"testing"
)

// A Bcc that the user wrote in their mail program stays, and stays hidden.
func TestDraftWithBcc(t *testing.T) {
	d := newDesk(t)
	u, a := d.add("me@home.test", d.ada.ID)
	u.Folder("Drafts", `\Drafts`)
	u.Put("Drafts", "From: me@home.test\nTo: kim@work.test\nBcc: Lee <lee@work.test>\nSubject: Offer\nMessage-Id: <b1@home.test>\n\nThree\n")
	d.ready(a)
	out := d.ok("mailbox_search", map[string]any{"query": "Offer", "folder": "drafts"})
	_, rest, ok := strings.Cut(out, `"id":"`)
	if !ok {
		t.Fatal(out)
	}
	id, _, _ := strings.Cut(rest, `"`)
	contains(t, d.ok("mailbox_read", map[string]any{"id": id}), "lee@work.test")
	out = d.ok("mailbox_draft", map[string]any{"to": []string{"kim@work.test"}, "subject": "Offer", "text": "Four", "replaces": id})
	_, rest, _ = strings.Cut(out, "Its id is ")
	d.ok("mailbox_send", map[string]any{"draft": strings.TrimSuffix(strings.Fields(rest)[0], ".")})
	got := d.mail.Got()
	if len(got) != 1 || strings.Join(got[0].To, " ") != "kim@work.test lee@work.test" || strings.Contains(string(got[0].Raw), "lee@") {
		t.Fatalf("%+v", got)
	}
}
