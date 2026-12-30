package apple_test

import (
	"strings"
	"testing"
)

func TestOneToolSavesEvents(t *testing.T) {
	w := newWorld(t, "Europe/Berlin", "calendar")
	w.b.answer = func(string, string, map[string]any) (any, error) {
		return m{"id": "X", "title": "Old", "start": "2026-03-05T13:00:00Z", "end": "2026-03-05T13:45:00Z"}, nil
	}
	id := w.field(w.want("calendar_event_save", m{"title": "Dentist", "start": "2026-03-06", "id": "", "scope": ""}, false, "Added."), "id")
	n := len(w.a.reqs)
	for says, args := range map[string]m{
		"calendar does not go with":          {"id": id, "title": "New", "calendar": "Work"},
		"scope does not go with":             {"title": "New", "start": "2026-03-06", "scope": "future"},
		"title is missing":                   {"start": "2026-03-06"},
		"start is missing":                   {"title": "Dentist"},
		"Nothing to change":                  {"id": id},
		"is not an id from these tools":      {"id": "17", "title": "New"},
		"The title cannot be empty":          {"id": id, "title": " "},
		"mean “Add an event”. Nothing was d": {"title": "x", "start": "2026-03-06", "scope": "this"},
	} {
		w.want("calendar_event_save", args, true, says)
	}
	for _, r := range w.a.reqs[n:] {
		if !strings.HasPrefix(r.Tool, "calendar_event_") || r.Preview != "" {
			t.Errorf("a mistake asks the user: %+v", r)
		}
	}
	w.want("calendar_event_save", m{"id": id, "start": "2026-03-10T15:00", "device": "MacBook"}, false, "Changed.")
	if c := w.lastCard(); c.Tool != "calendar_event_update" || !strings.HasPrefix(c.Title, "Change the event") {
		t.Errorf("the card is %+v", c)
	}
}

func TestOneToolReadsTheCalendar(t *testing.T) {
	w := newWorld(t, "Europe/Berlin", "calendar")
	w.b.answer = func(_, action string, _ map[string]any) (any, error) {
		if action == "apple_calendar_event" {
			return m{"id": "X", "title": "One", "start": "2026-03-05T13:00:00Z", "end": "2026-03-05T13:45:00Z"}, nil
		}
		return m{"items": []m{{"id": "X", "title": "Many", "name": "Work", "start": "2026-03-05T13:00:00Z", "end": "2026-03-05T13:45:00Z"}}}, nil
	}
	id := w.field(w.want("calendar_events", m{}, false, "Many"), "id")
	w.want("calendar_events", m{"id": id, "from": "2026-03-05", "to": "2026-03-06"}, false, "One")
	w.want("calendar_events", m{"calendars": true}, false, `"calendars"`)
	w.want("calendar_events", m{"calendars": true, "query": "x"}, true, "query does not go with")
}
