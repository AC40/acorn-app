package main

import (
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/mail"
	"slices"
	"strings"
	"testing"
	"time"

	"acorn/eval/month"
)

var macDay = time.Date(2031, 3, 3, 9, 0, 0, 0, time.UTC)

// testMac is a Mac with two inbox mails and two sent ones, and a list of what
// changed on it.
func testMac() (*mac, *[]string) {
	did := &[]string{}
	m := &mac{now: func() time.Time { return macDay }, did: func(kind month.ActionKind, text, event string) {
		*did = append(*did, string(kind)+" "+event+" "+text)
	}}
	for i, sent := range []bool{false, true, false, true} {
		m.Mails = append(m.Mails, macMail{ID: fmt.Sprintf("m%d", i+1), At: macDay.Add(time.Duration(i) * time.Hour), Sent: sent,
			From: macPerson{"Anna Berg", "anna@example.com"}, To: macPerson{"Jonas", "jonas@example.com"}, Subject: fmt.Sprintf("Offer %d", i+1), Text: "The offer for the lobby."})
	}
	return m, did
}

// ask sends one request as the server does and returns the answer as JSON
// values, or the error code.
func ask(t *testing.T, m *mac, action string, p map[string]any) (map[string]any, string) {
	t.Helper()
	raw, _ := json.Marshal(p)
	in := map[string]any{}
	_ = json.Unmarshal(raw, &in)
	out, code, _ := m.do(action, in)
	raw, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]any{}
	_ = json.Unmarshal(raw, &got)
	return got, code
}

func ids(answer map[string]any) string {
	var out []string
	items, _ := answer["items"].([]any)
	for _, x := range items {
		out = append(out, fmt.Sprint(x.(map[string]any)["id"]))
	}
	return strings.Join(out, " ")
}

func TestMailSearch(t *testing.T) {
	m, _ := testMac()
	for _, c := range []struct {
		name string
		p    map[string]any
		want string
	}{
		{"all mailboxes, newest first", map[string]any{}, "m4 m3 m2 m1"},
		{"the inbox", map[string]any{"mailbox": "INBOX"}, "m3 m1"},
		{"the sent mails, by the name the Mac gives them", map[string]any{"mailbox": "Sent Messages"}, "m4 m2"},
		{"the sent mails, by the German name", map[string]any{"mailbox": "Gesendet"}, "m4 m2"},
		{"words", map[string]any{"query": "lobby 3"}, "m3"},
		{"a sender who wrote nothing", map[string]any{"from": "holm"}, ""},
		{"a time span", map[string]any{"since": "2031-03-03T10:00:00Z", "before": "2031-03-03T12:00:00Z"}, "m3 m2"},
		{"unread mails: the user has read all", map[string]any{"unread": true}, ""},
	} {
		got, code := ask(t, m, "mail_search", c.p)
		if ids(got) != c.want || code != "" {
			t.Errorf("%s: %q %s, want %q", c.name, ids(got), code, c.want)
		}
	}
}

func TestLongListsComeInPages(t *testing.T) {
	m, _ := testMac()
	first, _ := ask(t, m, "mail_search", map[string]any{"limit": 3})
	if ids(first) != "m4 m3 m2" || first["next"] != "3" {
		t.Fatalf("first page %q, next %v", ids(first), first["next"])
	}
	last, _ := ask(t, m, "mail_search", map[string]any{"limit": 3, "cursor": first["next"]})
	if ids(last) != "m1" || last["next"] != nil {
		t.Fatalf("last page %q, next %v", ids(last), last["next"])
	}
}

func TestMailIsReadInPieces(t *testing.T) {
	m, _ := testMac()
	got, _ := ask(t, m, "mail", map[string]any{"id": "m1", "offset": 4, "limit": 5})
	if got["text"] != "offer" || got["offset"] != 4.0 || got["length"] != 24.0 {
		t.Fatalf("%v", got)
	}
	if _, code := ask(t, m, "mail", map[string]any{"id": "m9"}); code != "not_found" {
		t.Fatalf("code %q", code)
	}
}

// Events, reminders and contacts are made, read, changed and deleted, and the
// record of the month hears of each change.
func TestEntriesOfTheMac(t *testing.T) {
	for _, c := range []struct {
		noun, prefix   string
		create, change map[string]any
		read           string
		want           map[string]any
		did            []string
	}{
		{"calendar_event", "ev", map[string]any{"title": "Lunch", "start": "2031-03-04T11:00:00Z", "end": "2031-03-04T12:00:00Z"}, map[string]any{"title": "Late lunch"},
			"title", map[string]any{"title": "Late lunch", "calendar": "Kalender", "allDay": false},
			[]string{"change ev1 new event: Lunch 2031-03-04T11:00:00Z", "change ev1 changed event: Late lunch 2031-03-04T11:00:00Z", "delete ev1 deleted event: Late lunch 2031-03-04T11:00:00Z"}},
		{"reminder", "re", map[string]any{"title": "Call Anna", "dueDay": "2031-03-04"}, map[string]any{"due": "2031-03-05T08:00:00Z"},
			"title", map[string]any{"due": "2031-03-05T08:00:00Z", "dueDay": nil, "list": "Erinnerungen", "done": false},
			[]string{"change re1 new reminder: Call Anna 2031-03-04", "change re1 changed reminder: Call Anna", "delete re1 deleted reminder: Call Anna"}},
		{"contact", "co", map[string]any{"givenName": "Mia", "familyName": "Holm", "phones": []string{"123"}}, map[string]any{"phones": []string{"456"}},
			"name", map[string]any{"name": "Mia Holm"},
			[]string{"change co1 new contact: Mia Holm [123]", "change co1 changed contact: Mia Holm [456]", ""}},
	} {
		t.Run(c.noun, func(t *testing.T) {
			m, did := testMac()
			made, _ := ask(t, m, c.noun+"_create", c.create)
			id := c.prefix + "1"
			if made["id"] != id {
				t.Fatalf("made %v", made)
			}
			c.change["id"] = id
			if _, code := ask(t, m, c.noun+"_update", c.change); code != "" {
				t.Fatalf("update: %s", code)
			}
			got, _ := ask(t, m, c.noun, map[string]any{"id": id})
			for k, v := range c.want {
				if got[k] != v {
					t.Errorf("%s is %v, want %v", k, got[k], v)
				}
			}
			if !m.Made(id) {
				t.Error("an entry that the assistant made does not count as its own")
			}
			if c.did[2] == "" { // the app has no deleting of contacts
				if _, code := ask(t, m, c.noun+"_delete", map[string]any{"id": id}); code != "unknown_action" {
					t.Errorf("delete: %q", code)
				}
			} else {
				if _, code := ask(t, m, c.noun+"_delete", map[string]any{"id": id}); code != "" {
					t.Errorf("delete: %q", code)
				}
				for _, a := range []string{"", "_update", "_delete"} {
					if _, code := ask(t, m, c.noun+a, map[string]any{"id": id}); code != "not_found" {
						t.Errorf("%s%s of a deleted entry: %q", c.noun, a, code)
					}
				}
			}
			if want := slices.DeleteFunc(c.did, func(s string) bool { return s == "" }); !slices.Equal(*did, want) {
				t.Errorf("told of %q\nwant %q", *did, want)
			}
		})
	}
}

func TestRemindersByStateAndDay(t *testing.T) {
	m, _ := testMac()
	for _, p := range []map[string]any{{"title": "Yesterday", "dueDay": "2031-03-02"}, {"title": "Today", "due": "2031-03-03T15:00:00Z"}, {"title": "Some day"}, {"title": "Finished", "dueDay": "2031-03-03"}} {
		ask(t, m, "reminder_create", p)
	}
	ask(t, m, "reminder_update", map[string]any{"id": "re4", "done": true})
	for _, c := range []struct {
		p    map[string]any
		want string
	}{
		{map[string]any{}, "re1 re2 re3"},
		{map[string]any{"state": "done"}, "re4"},
		{map[string]any{"state": "all"}, "re1 re2 re3 re4"},
		{map[string]any{"dueFromDay": "2031-03-03"}, "re2"},
		{map[string]any{"dueToDay": "2031-03-02"}, "re1"},
		{map[string]any{"dueTo": "2031-03-03T16:00:00Z"}, "re2"},
	} {
		if got, _ := ask(t, m, "reminders_list", c.p); ids(got) != c.want {
			t.Errorf("%v: %q, want %q", c.p, ids(got), c.want)
		}
	}
	ask(t, m, "reminder_update", map[string]any{"id": "re2", "noDue": true})
	if got, _ := ask(t, m, "reminder", map[string]any{"id": "re2"}); got["due"] != nil {
		t.Errorf("still due at %v", got["due"])
	}
}

func TestReminderWithANewTimeRingsAgain(t *testing.T) {
	m, _ := testMac()
	ask(t, m, "reminder_create", map[string]any{"title": "Call Anna", "due": "2031-03-03T10:00:00Z"})
	a := m.Alarms()
	if len(a) != 1 || a[0].Text != "Erinnerung: Call Anna" {
		t.Fatalf("%v", a)
	}
	m.Rang(a[0].e)
	if got := m.Alarms(); len(got) != 0 {
		t.Fatalf("rings twice: %v", got)
	}
	ask(t, m, "reminder_update", map[string]any{"id": "re1", "due": "2031-03-03T11:00:00Z"})
	if got := m.Alarms(); len(got) != 1 {
		t.Fatalf("does not ring at the new time: %v", got)
	}
}

func TestUnknownActionIsRefused(t *testing.T) {
	m, _ := testMac()
	for _, a := range []string{"notes_list", "contact_delete", "_create", "mail_delete"} {
		if _, code := ask(t, m, a, map[string]any{}); code != "unknown_action" {
			t.Errorf("%s: %q", a, code)
		}
	}
}

// What the fake mail server hands out is a mail that a parser reads back.
func TestMailIsValid(t *testing.T) {
	m := macMail{ID: "m7", At: macDay, From: macPerson{"Jörg Müller", "joerg@example.com"}, To: macPerson{"Jonas", "jonas@example.com"},
		Subject: "Angebot für die Küche", Text: "Grüße\nJörg", Headers: map[string]string{"Reply-To": "other@example.com"}}
	read := func(m macMail) (*mail.Message, []string) {
		msg, err := mail.ReadMessage(strings.NewReader(string(m.raw())))
		if err != nil {
			t.Fatal(err)
		}
		kind, p, err := mime.ParseMediaType(msg.Header.Get("Content-Type"))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(kind, "multipart/") {
			b, _ := io.ReadAll(msg.Body)
			return msg, []string{kind + ": " + strings.TrimSpace(string(b))}
		}
		var parts []string
		for r := multipart.NewReader(msg.Body, p["boundary"]); ; {
			x, err := r.NextPart()
			if err == io.EOF {
				return msg, parts
			}
			if err != nil {
				t.Fatal(err)
			}
			b, _ := io.ReadAll(x)
			kind, _, _ := mime.ParseMediaType(x.Header.Get("Content-Type"))
			parts = append(parts, strings.TrimSpace(kind+" "+x.FileName()+": "+strings.TrimSpace(string(b))))
		}
	}
	msg, parts := read(m)
	from, err := msg.Header.AddressList("From")
	if err != nil || from[0].Name != "Jörg Müller" || from[0].Address != "joerg@example.com" {
		t.Errorf("from %v %v", from, err)
	}
	if s, _ := (&mime.WordDecoder{}).DecodeHeader(msg.Header.Get("Subject")); s != m.Subject {
		t.Errorf("subject %q", s)
	}
	if at, err := msg.Header.Date(); err != nil || !at.Equal(macDay) {
		t.Errorf("date %v %v", at, err)
	}
	if msg.Header.Get("Reply-To") != "other@example.com" || msg.Header.Get("Message-Id") == "" {
		t.Errorf("header %v", msg.Header)
	}
	if want := []string{"text/plain: Grüße\r\nJörg"}; !slices.Equal(parts, want) {
		t.Errorf("parts %q", parts)
	}

	m.Text = "Die Rechnung ist im Anhang."
	if _, parts := read(m); len(parts) != 2 || !strings.HasPrefix(parts[1], "application/pdf Dokument.pdf") {
		t.Errorf("a mail that speaks of an attachment has none: %q", parts)
	}
	m.HTML, m.Attach = "<p>Hallo</p>", map[string]string{"b.txt": "zwei", "a.txt": "eins"}
	if _, parts := read(m); !slices.Equal(parts, []string{"text/html : <p>Hallo</p>", "text/plain a.txt: eins", "text/plain b.txt: zwei"}) {
		t.Errorf("parts %q", parts)
	}
}
