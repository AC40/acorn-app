package apple_test

import "testing"

func TestOneToolSearchesAndReadsNotes(t *testing.T) {
	w := newWorld(t, "Europe/Berlin", "notes")
	w.b.answer = func(_, action string, p map[string]any) (any, error) {
		if action == "apple_note" {
			return m{"id": "N", "title": "Ideas", "text": "all of it", "length": 9, "offset": p["offset"]}, nil
		}
		return m{"items": []m{{"id": "N", "title": "Ideas", "snippet": "all"}}}, nil
	}
	id := w.field(w.want("note_search", m{"query": "all", "id": "", "offset": 0}, false, "<outside-data", `"notes"`), "id")
	w.want("note_search", m{"id": id, "query": "all"}, false, "<outside-data", "all of it")
	if w.a.reqs[len(w.a.reqs)-1].Tool != "note_read" {
		t.Errorf("read as %+v", w.a.reqs)
	}
}

func TestOneToolReadsMessages(t *testing.T) {
	w := newWorld(t, "Europe/Berlin", "messages")
	w.b.answer = func(string, string, map[string]any) (any, error) {
		return m{"items": []m{{"id": "C", "name": "Anna"}}, "chat": m{"name": "Anna"}}, nil
	}
	chat := w.field(w.want("message_read", m{}, false, "<outside-data", `"chats"`), "id")
	last := func(action, key string, want any) {
		t.Helper()
		if got := w.b.calls[len(w.b.calls)-1]; w.b.last[key] != want || got != action {
			t.Errorf("the device was asked %s with %v", got, w.b.last)
		}
	}
	w.want("message_read", m{"who": "Anna", "unread": true}, false, `"chats"`)
	last("mac apple_message_chats", "query", "Anna")
	w.want("message_read", m{"query": "lunch", "since": "2026-03-01"}, false, `"messages"`)
	last("mac apple_message_search", "query", "lunch")
	w.want("message_read", m{"chat": chat, "limit": 5}, false, `"messages"`)
	last("mac apple_message_read", "chat", "C")
	n := len(w.b.calls)
	w.want("message_read", m{"chat": chat, "query": "lunch"}, true, "query does not go with", "“Read a chat”")
	w.want("message_read", m{"query": "lunch", "who": "Anna"}, true, "who does not go with", "“Search messages”")
	w.want("message_read", m{"since": "2026-03-01"}, true, "since does not go with", "“List chats”")
	if len(w.b.calls) != n {
		t.Errorf("a mistake asks the device: %v", w.b.calls[n:])
	}
}
