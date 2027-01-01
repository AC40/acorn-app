package apple_test

import (
	"strings"
	"testing"
)

func TestOneToolSavesReminders(t *testing.T) {
	w := newWorld(t, "Europe/Berlin", "reminders")
	w.b.answer = func(string, string, map[string]any) (any, error) {
		return m{"id": "R", "title": "Tax", "dueDay": "2026-03-05", "list": "Home"}, nil
	}
	id := w.field(w.want("reminder_save", m{"title": "Tax", "done": false}, false, "Added."), "id")
	n := len(w.a.reqs)
	for says, args := range map[string]m{
		"done does not go with":         {"title": "Tax", "done": true},
		"title is missing":              {"due": "2026-03-05"},
		"Nothing to change":             {"id": id},
		"is not an id from these tools": {"id": "Tax", "done": true},
	} {
		w.want("reminder_save", args, true, says)
	}
	for _, r := range w.a.reqs[n:] {
		if r.Preview != "" {
			t.Errorf("a mistake asks the user: %+v", r)
		}
	}
	w.want("reminder_save", m{"id": id, "done": true}, false, "Changed.")
	if c := w.lastCard(); c.Tool != "reminder_update" || c.Title != "Tick off the reminder: Tax" {
		t.Errorf("the card is %+v", c)
	}
}

func TestOneToolSavesContacts(t *testing.T) {
	w := newWorld(t, "Europe/Berlin", "contacts")
	w.b.answer = func(_, action string, _ map[string]any) (any, error) {
		one := m{"id": "C", "name": "Anna", "birthday": "1990-03-05"}
		if action == "apple_contact_find" {
			return m{"items": []m{one}}, nil
		}
		return one, nil
	}
	id := w.field(w.want("contact_save", m{"givenName": "Anna", "id": ""}, false, "Added."), "id")
	if c := w.lastCard(); c.Tool != "contact_create" {
		t.Errorf("the card is %+v", c)
	}
	w.want("contact_save", m{"id": id, "jobTitle": "Chef"}, false, "Changed.")
	if c := w.lastCard(); c.Tool != "contact_update" || !strings.HasPrefix(c.Title, "Change the contact: Anna") {
		t.Errorf("the card is %+v", c)
	}
	w.want("contact_save", m{"id": id}, true, "Nothing to change")
	w.want("contact_save", m{"jobTitle": "Chef"}, true, "Give at least a givenName")
	w.want("contact_find", m{"id": id, "query": "Anna"}, false, "1990-03-05")
	w.want("contact_find", m{"query": "Anna"}, false, `"contacts"`)
	w.want("contact_find", m{}, true, "query is empty")
}
