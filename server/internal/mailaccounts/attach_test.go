package mailaccounts

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"acorn/internal/approvals"
	"acorn/internal/domain"
	"acorn/internal/mailbox"
)

// home writes a file into the home folder of Ada.
func (d *desk) home(name, text string) {
	d.t.Helper()
	dir, err := d.s.Files.EnsureHome(d.ada.Handle)
	if err != nil {
		d.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
		d.t.Fatal(err)
	}
}

func (d *desk) copies() int {
	l, _ := os.ReadDir(d.s.Files.UploadsDir())
	return len(l)
}

func onCard(t *testing.T, r approvals.Request) approvals.Email {
	t.Helper()
	var m approvals.Email
	if err := json.Unmarshal(r.Input, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestSendFilesAndBcc(t *testing.T) {
	d := newDesk(t)
	u, a := d.add("me@home.test", d.ada.ID)
	d.ready(a)
	d.home("Übersicht 1.csv", "a,b\n1,2\n")
	d.home("old.eml", "Subject: x\n\nhello\n")
	n := note("kim@work.test")
	n["bcc"], n["files"] = []string{"Lee <lee@secret.test>", "kim@work.test"}, []string{"Übersicht 1.csv", "~/old.eml"}
	d.answer = func(r approvals.Request) approvals.Decision {
		// The bot changes its file while the card waits.
		d.home("Übersicht 1.csv", "changed")
		return approvals.Decision{Allowed: true}
	}
	contains(t, d.ok("mailbox_send", n), "hidden from the others (Bcc) to lee@secret.test", "Übersicht 1.csv (8 bytes)")
	c := d.cards()[0]
	contains(t, c.Preview, "Bcc (hidden from the others): lee@secret.test", "Files: Übersicht 1.csv (8 bytes), old.eml")
	if m := onCard(t, c); len(m.Files) != 2 || !strings.HasPrefix(m.Files[0].URL, "/api/uploads/") || m.Files[0].MimeType != "text/csv" || strings.Join(m.Bcc, " ") != "lee@secret.test" {
		t.Fatalf("%+v", m)
	}
	var warned []string
	for _, w := range approvals.Warnings(c) {
		warned = append(warned, w.Text)
	}
	contains(t, strings.Join(warned, "\n"), "2 people (1 in Bcc)", "Sends Übersicht 1.csv (8 bytes)")

	got := d.mail.Got()[0]
	if strings.Join(got.To, " ") != "kim@work.test lee@secret.test" {
		t.Fatalf("%v", got.To)
	}
	if raw := strings.ToLower(string(got.Raw)); strings.Contains(raw, "bcc:") || strings.Contains(raw, "secret.test") {
		t.Fatalf("the others can see the hidden recipient:\n%s", got.Raw)
	}
	m := mailbox.ParseMessage(got.Raw)
	if len(m.Files) != 2 || m.Files[0].Name != "Übersicht 1.csv" || m.Files[1].Name != "old.eml" || !strings.Contains(m.Text, "is noon fine?") {
		t.Fatalf("%+v", m)
	}
	contains(t, string(got.Raw), "YSxiCjEsMgo=")
	without(t, string(got.Raw), "message/rfc822")
	if own := mailbox.ParseMessage([]byte(u.Mails("Sent")[0])); strings.Join(own.Bcc, " ") != "lee@secret.test" || len(own.Files) != 2 {
		t.Fatalf("the user's own copy: %+v", own)
	}
	if n := d.copies(); n != 0 {
		t.Fatalf("%d copies are left that nothing names", n)
	}

	// Another file under the same name makes another mail; the same one not.
	d.no("mailbox_send", map[string]any{"to": n["to"], "bcc": n["bcc"], "subject": n["subject"], "text": n["text"], "files": []string{"nope.pdf"}}, "does not exist")
	d.ok("mailbox_send", n)
	d.no("mailbox_send", n, "already went out")
}

func TestSendFilesNot(t *testing.T) {
	d := newDesk(t)
	_, a := d.add("me@home.test", d.ada.ID)
	d.ready(a)
	d.home("a.txt", "a")
	big := filepath.Join(d.s.Files.HomeDir(d.ada.Handle), "big.bin")
	if err := os.WriteFile(big, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(big, maxOutBytes); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/etc/passwd", filepath.Join(d.s.Files.HomeDir(d.ada.Handle), "link")); err != nil {
		t.Fatal(err)
	}
	for _, x := range []struct {
		files []string
		want  string
	}{{[]string{"/etc/passwd"}, "outside your home folder"}, {[]string{"../bob/x"}, "outside your home folder"}, {[]string{"link"}, "outside your home folder"},
		{[]string{"."}, "cannot be read"}, {[]string{"a.txt", "big.bin"}, "too large"}, {slices.Repeat([]string{"a.txt"}, maxOutFiles+1), "10 files at most"}} {
		n := note("kim@work.test")
		n["files"] = x.files
		d.no("mailbox_send", n, x.want)
	}
	// Somebody changes the copy that the user has seen.
	d.answer = func(r approvals.Request) approvals.Decision {
		up, err := d.st.Upload(d.ctx, onCard(t, r).Files[0].ID)
		if err != nil {
			t.Error(err)
		}
		if err := os.WriteFile(up.Path, []byte("b"), 0o600); err != nil {
			t.Error(err)
		}
		return approvals.Decision{Allowed: true}
	}
	n := note("kim@work.test")
	n["files"] = []string{"a.txt"}
	d.no("mailbox_send", n, "no longer the file that the user was shown")
	if len(d.mail.Got()) != 0 || d.copies() != 0 {
		t.Fatalf("%d mails, %d copies", len(d.mail.Got()), d.copies())
	}
}

func TestSendWithoutTheFileTheUserTookOff(t *testing.T) {
	d := newDesk(t)
	_, a := d.add("me@home.test", d.ada.ID)
	d.ready(a)
	d.home("a.txt", "one")
	d.home("b.txt", "two")
	d.answer = func(r approvals.Request) approvals.Decision {
		m := onCard(t, r)
		m.Bcc, m.Files = nil, m.Files[1:]
		return approvals.Decision{Allowed: true, Input: domain.MustJSON(m)}
	}
	n := note("kim@work.test")
	n["files"], n["bcc"] = []string{"a.txt", "b.txt"}, []string{"lee@work.test"}
	d.ok("mailbox_send", n)
	got := d.mail.Got()[0]
	if m := mailbox.ParseMessage(got.Raw); len(m.Files) != 1 || m.Files[0].Name != "b.txt" || len(got.To) != 1 {
		t.Fatalf("%v %+v", got.To, m.Files)
	}
}

func TestDraftsWithFiles(t *testing.T) {
	d := newDesk(t)
	u, a := d.add("me@home.test", d.ada.ID)
	d.ready(a)
	d.home("offer.pdf", "%PDF-1.7 offer")
	id := func(s string) string {
		_, rest, _ := strings.Cut(s, "Its id is ")
		return strings.TrimSuffix(strings.Fields(rest)[0], ".")
	}
	first := id(d.ok("mailbox_draft", map[string]any{"to": []string{"kim@work.test"}, "bcc": []string{"lee@work.test"}, "files": []string{"offer.pdf"}, "subject": "Offer", "text": "One"}))
	if m := mailbox.ParseMessage([]byte(u.Mails("Drafts")[0])); len(m.Files) != 1 || strings.Join(m.Bcc, " ") != "lee@work.test" {
		t.Fatalf("%+v", m)
	}
	// Other words, same file and same people.
	second := id(d.ok("mailbox_draft", map[string]any{"to": []string{"kim@work.test"}, "subject": "Offer", "text": "Two", "replaces": first}))
	d.no("mailbox_send", map[string]any{"draft": second, "files": []string{"offer.pdf"}}, "not both")
	d.ok("mailbox_send", map[string]any{"draft": second})
	c := d.cards()
	if m := onCard(t, c[len(c)-1]); len(m.Files) != 1 || m.Files[0].Name != "offer.pdf" || strings.Join(m.Bcc, " ") != "lee@work.test" {
		t.Fatalf("%+v", m)
	}
	got := d.mail.Got()
	if len(got) != 1 || strings.Join(got[0].To, " ") != "kim@work.test lee@work.test" || strings.Contains(string(got[0].Raw), "lee@") {
		t.Fatalf("%+v", got)
	}
	contains(t, string(got[0].Raw), "JVBERi0xLjcgb2ZmZXI=", "Two")
	third := id(d.ok("mailbox_draft", map[string]any{"to": []string{"kim@work.test"}, "files": []string{"offer.pdf"}, "subject": "Next", "text": "One"}))
	d.ok("mailbox_draft", map[string]any{"to": []string{"kim@work.test"}, "files": []string{}, "subject": "Next", "text": "Bare", "replaces": third})
	if l := u.Mails("Drafts"); len(l) != 1 || len(mailbox.ParseMessage([]byte(l[0])).Files) != 0 {
		t.Fatalf("%q", l)
	}
	if n := d.copies(); n != 0 {
		t.Fatalf("%d copies are left", n)
	}
}
