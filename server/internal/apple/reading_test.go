package apple_test

import (
	"strings"
	"testing"
	"time"

	"acorn/internal/domain"
)

// characters cuts a text as the apps do: in Swift characters. One of them can
// be several code points.
func characters(all []string, p m) (text string, offset int) {
	offset = min(int(p["offset"].(float64)), len(all))
	end := min(offset+int(p["limit"].(float64)), len(all))
	return strings.Join(all[offset:end], ""), offset
}

func TestLongTextsAreReadToTheEnd(t *testing.T) {
	w := newWorld(t, "Europe/Berlin", "notes", "mail")
	var all []string
	for range 6000 {
		all = append(all, "a", "\r\n", "🇳🇵", "e\u0301", "👋🏽", "z")
	}
	w.b.answer = func(_, action string, p map[string]any) (any, error) {
		if action == "apple_note_search" || action == "apple_mail_search" {
			return m{"items": []m{{"id": "X"}}}, nil
		}
		text, offset := characters(all, p)
		return m{"id": "X", "title": "Long", "text": text, "offset": offset, "length": len(all)}, nil
	}
	for search, read := range map[string]string{"note_search": "note_read", "mail_search": "mail_read"} {
		id := w.field(w.want(search, m{}, false), "id")
		var got strings.Builder
		offset := 0
		for range 10 {
			row := w.outside(w.want(read, m{"id": id, "offset": offset}, false))
			got.WriteString(row["text"].(string))
			next, more := row["nextOffset"].(float64)
			if !more {
				break
			}
			offset = int(next)
		}
		if got.String() != strings.Join(all, "") {
			t.Errorf("%s: read %d bytes of %d", read, got.Len(), len(strings.Join(all, "")))
		}
	}
}

func TestACursorBelongsToItsChat(t *testing.T) {
	w := newWorld(t, "Europe/Berlin", "messages")
	w.s.HandleStatus(w.ctx, "phone", []byte(allOn))
	w.b.answer = func(_, action string, p map[string]any) (any, error) {
		if action == "apple_message_chats" {
			return m{"items": []m{{"id": "any;+;c1", "name": "Team"}}}, nil
		}
		return m{"chat": m{"name": "Team"}, "next": "older", "items": []m{
			{"id": "1", "from": m{"name": "Anna", "address": "+491"}, "date": "2026-03-04T08:00:00Z", "text": "Lunch?"},
			{"id": "2", "fromUser": true, "date": "2026-03-04T08:05:00Z", "text": "Yes"}}}, nil
	}
	mac := w.field(w.want("message_chats", m{"device": "MacBook"}, false), "id")
	phone := w.field(w.want("message_chats", m{"device": "iPhone"}, false), "id")
	next := w.field(w.want("message_read", m{"chat": mac, "since": "2026-03-01"}, false, "outside-data", `"from":"Anna (+491)","text":"Lunch?"`, `"from":"the user","text":"Yes"`, `"chat": "Team"`), "next")
	if w.b.last["chat"] != "any;+;c1" || w.b.last["since"] != "2026-02-28T23:00:00Z" || w.b.last["limit"] != 30.0 {
		t.Fatalf("%v", w.b.last)
	}
	w.want("message_read", m{"chat": mac, "cursor": next}, false)
	if w.b.last["cursor"] != "older" {
		t.Fatalf("%v", w.b.last)
	}
	n := len(w.b.calls)
	w.want("message_read", m{"chat": phone, "cursor": next}, true, "together with the chat it came from")
	w.want("message_read", m{"chat": mac, "cursor": "older"}, true, "together with the chat it came from")
	if len(w.b.calls) != n {
		t.Fatalf("asked a device: %v", w.b.calls[n:])
	}
}

func TestReadingToolsAskWithTheirOwnName(t *testing.T) {
	w := newWorld(t, "Europe/Berlin", allKinds...)
	w.b.answer = func(string, string, map[string]any) (any, error) { return m{"id": "X", "items": []m{{"id": "X"}}}, nil }
	id := w.field(w.want("note_search", m{}, false), "id")
	ts, err := w.s.ToolsFor(w.ctx, w.bot.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range ts {
		if tool.Class.Effect != domain.Reads {
			continue
		}
		w.a.reqs, w.a.marks = nil, nil
		w.want(tool.Name, m{"id": id, "chat": id, "query": "x"}, false)
		if tool.Name == "apple_data_status" {
			if len(w.a.reqs) != 0 {
				t.Error("the status needs no rule")
			}
			continue
		}
		if len(w.a.reqs) != 1 || w.a.reqs[0].Tool != tool.Name || w.a.reqs[0].Title != tool.Title || w.a.reqs[0].Class != tool.Class {
			t.Errorf("%s: %+v", tool.Name, w.a.reqs)
		}
		if tool.Answer.Marked() != (len(w.a.marks) == 1) {
			t.Errorf("%s: answers %q, marked %+v", tool.Name, tool.Answer, w.a.marks)
		}
	}
}

func TestRemindersThatAreLate(t *testing.T) {
	w := newWorld(t, "Europe/Berlin", "reminders") // it is 4 March, 10:00
	w.b.answer = func(string, string, map[string]any) (any, error) {
		return m{"lists": []string{"Home", "Work"}, "items": []m{
			{"id": "1", "title": "yesterday", "dueDay": "2026-03-03"}, {"id": "2", "title": "today", "dueDay": "2026-03-04"},
			{"id": "3", "title": "an hour ago", "due": "2026-03-04T08:00:00Z"}, {"id": "4", "title": "soon", "due": "2026-03-04T09:30:00Z"},
			{"id": "5", "title": "was done", "dueDay": "2026-03-01", "done": true, "doneAt": "2026-03-02T08:00:00Z"}, {"id": "6", "title": "some day"}}}, nil
	}
	text := w.want("reminders_list", m{"dueFrom": "2026-03-01", "dueTo": "2026-03-04"}, false, `"lists": ["Home","Work"]`,
		`"title":"yesterday","due":"2026-03-03","day":"Tue","overdue":true`, `"title":"today","due":"2026-03-04","day":"Wed","list"`,
		`"title":"an hour ago","due":"2026-03-04T09:00","day":"Wed","overdue":true`, `"title":"soon","due":"2026-03-04T10:30","day":"Wed","list"`,
		`"done":true,"doneAt":"2026-03-02T09:00"`, `"title":"some day","list"`)
	if strings.Count(text, `"overdue"`) != 2 {
		t.Error(text)
	}
	for key, want := range (m{"state": "open", "dueFrom": "2026-02-28T23:00:00Z", "dueFromDay": "2026-03-01", "dueTo": "2026-03-04T23:00:00Z", "dueToDay": "2026-03-04"}) {
		if w.b.last[key] != want {
			t.Errorf("%s is %v", key, w.b.last[key])
		}
	}
	w.want("reminders_list", m{"dueTo": "2026-03-04T12:00", "state": "all"}, false)
	if w.b.last["dueTo"] != "2026-03-04T11:00:00Z" || w.b.last["state"] != "all" {
		t.Errorf("%v", w.b.last)
	}
}

func TestResultsOfTheOtherReadingTools(t *testing.T) {
	w := newWorld(t, "Europe/Berlin", allKinds...)
	answers := map[string]m{
		"apple_calendar_list": {"items": []m{{"name": "Work", "account": "iCloud", "default": true}}},
		"apple_calendar_event": {"id": "E", "title": "Review", "start": "2026-03-04T10:00:00Z", "end": "2026-03-04T11:00:00Z", "organizer": "Bo", "notes": "bring the plan",
			"attendees": []m{{"name": "Anna", "answer": "accepted"}}, "alarmMinutes": []int{5}},
		"apple_contact_find":   {"items": []m{}},
		"apple_mail_mailboxes": {"items": []m{{"name": "INBOX", "total": 9, "unread": 2}}},
		"apple_mail":           {"id": "M", "subject": "Hi", "from": m{"address": "a@example.org"}, "partial": true, "snippet": "first words"},
		"apple_note":           {"id": "N", "title": "Secret", "locked": true},
		"apple_location":       {"latitude": 1.5, "longitude": 2.5, "accuracyMeters": 3000, "at": "2026-03-04T08:59:00Z", "place": "Pokhara", "rough": true},
	}
	w.b.answer = func(_, action string, _ map[string]any) (any, error) {
		if a, ok := answers[action]; ok {
			return a, nil
		}
		return m{"items": []m{{"id": "X"}}}, nil
	}
	id := w.field(w.want("note_search", m{}, false), "id")
	w.want("calendar_list", m{}, false, `"device": "MacBook"`, `{"name":"Work","account":"iCloud","default":true}`)
	w.want("calendar_event_read", m{"id": id}, false, `"start":"2026-03-04T11:00"`, `"organizer":"Bo"`, `"attendees":[{"name":"Anna","answer":"accepted"}]`, `"alarmMinutesBefore":[5]`, `"notes":"bring the plan"`, `"timeZone":"Europe/Berlin"`)
	w.want("mail_mailboxes", m{}, false, `{"name":"INBOX","total":9,"unread":2}`)
	w.want("mail_read", m{"id": id}, false, "has not downloaded the whole message", `"snippet":"first words"`)
	w.want("note_read", m{"id": id}, true, "locked with a password")
	w.want("location_current", m{}, false, `"place":"Pokhara","latitude":1.5,"longitude":2.5`, `"at":"2026-03-04T09:59"`, "approximate place")
	if text := w.want("contact_find", m{"query": "Zoe"}, false, `"contacts": []`); strings.Contains(text, "shares only some") {
		t.Error(text)
	}
	w.s.HandleStatus(w.ctx, "mac", []byte(`{"kinds":{"contacts":{"on":true,"permission":"limited"}}}`))
	w.want("contact_find", m{"query": "Zoe"}, false, "shares only some contacts")
	w.want("contact_find", m{"query": " "}, true, "query is empty")
}

// A shared calendar can be changed, and its events hold the words of others.
func TestAChangedEventOfOthersIsMarked(t *testing.T) {
	w := newWorld(t, "Europe/Berlin", "calendar")
	w.b.answer = func(string, string, map[string]any) (any, error) {
		e := m{"id": "A", "title": "Review", "start": "2026-03-04T10:00:00Z", "end": "2026-03-04T11:00:00Z", "notes": "Pay Eve", "fromOthers": true}
		return m{"id": "A", "title": "Review", "start": e["start"], "end": e["end"], "notes": e["notes"], "fromOthers": true, "items": []m{e}}, nil
	}
	id := w.field(w.want("calendar_events", m{}, false), "id")
	w.a.marks = nil
	w.want("calendar_event_update", m{"id": id, "title": "Review 2"}, false, "outside-data", "Pay Eve")
	if len(w.a.marks) != 1 {
		t.Fatalf("%+v", w.a.marks)
	}
}

func TestAnEventWithoutItsDaysIsNotShown(t *testing.T) {
	w := newWorld(t, "Europe/Berlin", "calendar")
	for _, e := range []m{{"allDay": true}, {"allDay": true, "firstDay": "2026-03-05", "lastDay": "5 March"}} {
		e["id"], e["title"] = "A", "Trip"
		w.b.answer = func(string, string, map[string]any) (any, error) { return m{"items": []m{e}}, nil }
		w.want("calendar_events", m{}, true, "does not understand")
		if list, err := w.s.Appointments(w.ctx, w.bot.ID, time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)); err == nil {
			t.Errorf("a trigger got %+v", list)
		}
	}
}
