package apple_test

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"acorn/internal/approvals"
	"acorn/internal/domain"
	"acorn/internal/tools"
)

func (w *world) lastCard() approvals.Request { return w.a.reqs[len(w.a.reqs)-1] }

func TestWhatTheAppsGetForAChange(t *testing.T) {
	w := newWorld(t, "Europe/Berlin", "calendar", "reminders", "contacts", "notes")
	w.b.answer = func(_, action string, _ map[string]any) (any, error) {
		return m{"id": "X", "title": "Old", "name": "Old", "start": "2026-03-05T13:00:00Z", "end": "2026-03-05T13:45:00Z"}, nil
	}
	event := w.field(w.want("calendar_event_create", m{"title": "a", "start": "2026-03-06"}, false), "id")
	for _, c := range []struct {
		tool string
		args m
		want m
	}{
		{"calendar_event_create", m{"title": "Call", "start": "2026-03-06T10:00", "calendar": "Work", "location": "Rome", "url": "https://example.org", "notes": "n", "alarmMinutesBefore": []int{10, 0},
			"repeat": m{"every": "week", "days": []string{"mon"}, "until": "2026-12-31"}},
			m{"title": "Call", "allDay": false, "start": "2026-03-06T09:00:00Z", "end": "2026-03-06T10:00:00Z", "timeZone": "Europe/Berlin", "calendar": "Work", "location": "Rome", "url": "https://example.org", "notes": "n", "alarmMinutes": []int{10, 0},
				"repeat": m{"every": "week", "interval": 1, "days": []string{"mon"}, "until": "2026-12-31"}}},
		{"calendar_event_create", m{"title": "Trip", "start": "2026-03-06", "end": "2026-03-08"},
			m{"title": "Trip", "allDay": true, "firstDay": "2026-03-06", "lastDay": "2026-03-08"}},
		{"calendar_event_update", m{"id": event, "location": "", "alarmMinutesBefore": []int{}},
			m{"id": "X", "location": "", "alarmMinutes": []int{}, "scope": "this"}},
		{"calendar_event_update", m{"id": event, "title": "New", "repeat": m{"every": "day", "interval": 2, "count": 3}},
			m{"id": "X", "title": "New", "repeat": m{"every": "day", "interval": 2, "count": 3}, "scope": "future"}},
		{"calendar_event_delete", m{"id": event, "scope": "future"}, m{"id": "X", "scope": "future"}},
		{"reminder_create", m{"title": "Tax", "due": "2026-03-05T10:00", "list": "Home", "priority": "high", "repeat": m{"every": "year"}},
			m{"title": "Tax", "due": "2026-03-05T09:00:00Z", "timeZone": "Europe/Berlin", "list": "Home", "priority": "high", "repeat": m{"every": "year", "interval": 1}}},
		{"reminder_update", m{"id": event, "due": "2026-03-05", "notes": "", "url": "https://example.org"}, m{"id": "X", "dueDay": "2026-03-05", "notes": "", "url": "https://example.org"}},
		{"reminder_update", m{"id": event, "due": "", "done": false}, m{"id": "X", "noDue": true, "done": false}},
		{"reminder_delete", m{"id": event}, m{"id": "X"}},
		{"contact_create", m{"givenName": "Mila", "birthday": "--02-29", "phones": []m{{"label": "home", "value": "+491"}}}, m{"givenName": "Mila", "birthday": "--02-29", "phones": []m{{"label": "home", "value": "+491"}}}},
		{"contact_update", m{"id": event, "jobTitle": "", "emails": []m{}}, m{"id": "X", "jobTitle": "", "emails": []m{}}},
		{"note_create", m{"title": "Ideas", "text": "a", "folder": "Work"}, m{"title": "Ideas", "text": "a", "folder": "Work"}},
	} {
		var want m
		_ = json.Unmarshal(domain.MustJSON(c.want), &want)
		var card approvals.Request
		for i, name := range []string{c.tool, tools.ListedName(c.tool)} {
			w.want(name, c.args, false)
			if !reflect.DeepEqual(w.b.last, want) {
				t.Errorf("%s, called as %s:\n got %s\nwant %s", c.tool, name, domain.MustJSON(w.b.last), domain.MustJSON(want))
			}
			if i == 0 {
				card = w.lastCard()
			} else if got := w.lastCard(); !reflect.DeepEqual(got, card) {
				t.Errorf("%s, called as %s, asks\n%+v\nnot\n%+v", c.tool, name, got, card)
			}
		}
	}
}

func TestTheReminderCard(t *testing.T) {
	w := newWorld(t, "Europe/Berlin", "reminders")
	cur := m{"id": "R", "title": "Tax", "dueDay": "2026-03-05", "list": "Home"}
	w.b.answer = func(string, string, map[string]any) (any, error) { return cur, nil }
	id := w.field(w.want("reminder_create", m{"title": "Tax"}, false), "id")
	for _, c := range []struct {
		args           m
		title, preview string
	}{
		{m{"done": true}, "Tick off the reminder: Tax", "Now: Tax, due Thu 5 Mar 2026, all day\nTick it off"},
		{m{"done": true, "notes": "paid"}, "Change the reminder: Tax", "Now: Tax, due Thu 5 Mar 2026, all day\nNotes: paid\nTick it off"},
		{m{"done": false}, "Change the reminder: Tax", "Now: Tax, due Thu 5 Mar 2026, all day\nOpen it again"},
		{m{"title": "Taxes", "due": ""}, "Change the reminder: Tax", "Now: Tax, due Thu 5 Mar 2026, all day\nNew title: Taxes\nDue: (removed)"},
	} {
		c.args["id"] = id
		w.want("reminder_update", c.args, false, "Changed.")
		if got := w.lastCard(); got.Title != c.title || got.Preview != c.preview || got.Tool != "reminder_update" || got.Class.Effect != domain.Works {
			t.Errorf("%v: %q %q", c.args, got.Title, got.Preview)
		}
	}
	n := len(w.a.reqs)
	w.want("reminder_update", m{"id": id}, true, "Nothing to change")
	w.want("reminder_update", m{"id": id, "title": " "}, true, "title cannot be empty")
	w.want("reminder_update", m{"id": id, "priority": "urgent"}, true, "none, low, medium or high")
	cur["readOnly"] = true
	w.want("reminder_update", m{"id": id, "done": true}, true, `The list "Home" cannot be changed`)
	if len(w.a.reqs) != n {
		t.Fatal("asked the user about a change that cannot be made")
	}
}

func TestTheContactCardNamesWhatGoesAway(t *testing.T) {
	w := newWorld(t, "Europe/Berlin", "contacts")
	w.b.answer = func(string, string, map[string]any) (any, error) {
		return m{"id": "C", "name": "Anna", "phones": []m{{"label": "home", "value": "+491"}, {"label": "work", "value": "+492"}}, "emails": []m{{"value": "a@example.org"}}}, nil
	}
	id := w.field(w.want("contact_read", m{"id": w.field(w.want("contact_create", m{"givenName": "Anna"}, false), "id")}, false, `"name":"Anna"`), "id")
	w.want("contact_update", m{"id": id, "phones": []m{{"label": "mobile", "value": "+492"}, {"value": "+493"}}, "emails": []m{}}, false, "Changed.")
	if c := w.lastCard(); c.Title != "Change the contact: Anna" || c.Preview != "Phone (mobile): +492\nPhone: +493\nEmail: (all removed)\nRemoves phone: +491\nRemoves email: a@example.org" {
		t.Fatalf("%q %q", c.Title, c.Preview)
	}
	w.want("contact_update", m{"id": id}, true, "Nothing to change")
	w.want("contact_update", m{"id": id, "birthday": "5 March"}, true, "birthday must look like")
}

func TestTheCardOfAnEventHoldsTheWholeTitle(t *testing.T) {
	w := newWorld(t, "Europe/Berlin", "calendar")
	w.b.answer = func(string, string, map[string]any) (any, error) { return m{"id": "A"}, nil }
	title := strings.Repeat("a", 300)
	w.want("calendar_event_create", m{"title": title, "start": "2026-03-06"}, false)
	if c := w.lastCard(); !strings.HasPrefix(c.Preview, title+"\n") {
		t.Fatalf("the user does not see what is written: %q", c.Preview)
	}
}

func TestMovingAnAllDayEventKeepsItsLength(t *testing.T) {
	w := newWorld(t, "Europe/Berlin", "calendar")
	w.b.answer = func(string, string, map[string]any) (any, error) {
		return m{"id": "A", "title": "Trip", "allDay": true, "firstDay": "2026-03-27", "lastDay": "2026-03-30"}, nil
	}
	id := w.field(w.want("calendar_event_create", m{"title": "x", "start": "2026-03-06"}, false), "id")
	w.want("calendar_event_update", m{"id": id, "start": "2026-04-01"}, false)
	if w.b.last["firstDay"] != "2026-04-01" || w.b.last["lastDay"] != "2026-04-04" {
		t.Fatalf("%v", w.b.last)
	}
	w.want("calendar_event_update", m{"id": id, "end": "2026-03-28"}, false)
	if w.b.last["firstDay"] != "2026-03-27" || w.b.last["lastDay"] != "2026-03-28" {
		t.Fatalf("%v", w.b.last)
	}
}

func TestTheReasonOfARefusalReachesTheBot(t *testing.T) {
	w := newWorld(t, "Europe/Berlin", "notes")
	for outcome, want := range map[string]string{
		domain.DecisionDeny:        "The user did not allow this",
		approvals.OutcomeExpired:   "Nobody answered",
		approvals.OutcomeRule:      "An approval rule blocks this",
		approvals.OutcomeCancelled: "The request was cancelled",
		approvals.OutcomeReview:    "safety check",
	} {
		w.a.answer = approvals.Decision{Outcome: outcome}
		w.want("note_create", m{"title": "a", "text": "b"}, true, want)
	}
	if len(w.b.calls) != 0 {
		t.Fatalf("done without a yes: %v", w.b.calls)
	}
}

func TestADayThatStartsWithoutAMidnight(t *testing.T) {
	w := newWorld(t, "America/Santiago", "calendar", "reminders")
	w.b.answer = func(string, string, map[string]any) (any, error) { return m{"id": "A", "items": []m{}}, nil }
	w.want("reminder_create", m{"title": "Vote", "due": "2026-09-06"}, false)
	if w.b.last["dueDay"] != "2026-09-06" || !strings.Contains(w.lastCard().Preview, "Due: Sun 6 Sep 2026") {
		t.Errorf("%v %q", w.b.last, w.lastCard().Preview)
	}
	w.want("calendar_event_create", m{"title": "Trip", "start": "2026-09-06", "end": "2026-09-06"}, false)
	if w.b.last["firstDay"] != "2026-09-06" || w.b.last["lastDay"] != "2026-09-06" {
		t.Errorf("%v", w.b.last)
	}
	w.want("calendar_events", m{"from": "2026-09-06", "to": "2026-09-06"}, false)
	if w.b.last["from"] != "2026-09-06T04:00:00Z" || w.b.last["to"] != "2026-09-07T03:00:00Z" || w.b.last["fromDay"] != "2026-09-06" || w.b.last["toDay"] != "2026-09-06" {
		t.Errorf("%v", w.b.last)
	}
}

func TestNoToolChangesAnythingWithoutAYes(t *testing.T) {
	w := newWorld(t, "Europe/Berlin", allKinds...)
	w.b.answer = func(_, action string, _ map[string]any) (any, error) {
		if action == "apple_message_target" {
			return m{"people": []m{{"name": "Anna", "address": "+49301234567"}}, "service": "iMessage"}, nil
		}
		return m{"id": "X", "title": "Old", "name": "Old", "start": "2026-03-05T13:00:00Z", "end": "2026-03-05T13:45:00Z"}, nil
	}
	id := w.field(w.want("calendar_event_create", m{"title": "a", "start": "2026-03-06"}, false), "id")
	args := map[string]m{
		"calendar_event_create": {"title": "a", "start": "2026-03-06"},
		"calendar_event_update": {"id": id, "title": "New"},
		"calendar_event_delete": {"id": id},
		"reminder_create":       {"title": "Tax"},
		"reminder_update":       {"id": id, "title": "Taxes"},
		"reminder_delete":       {"id": id},
		"contact_create":        {"givenName": "Mila"},
		"contact_update":        {"id": id, "jobTitle": "Chef"},
		"note_create":           {"title": "Ideas", "text": "a"},
		"message_send":          {"to": "+49 30 1234567", "text": "a"},
	}
	ts, err := w.s.ToolsFor(w.ctx, w.bot.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range ts {
		if tool.Class.Effect == domain.Reads || tool.Forms() != nil {
			continue
		}
		a, ok := args[tool.Name]
		if !ok {
			t.Errorf("%s changes something: give it arguments here", tool.Name)
			continue
		}
		for _, name := range []string{tool.Name, tools.ListedName(tool.Name)} {
			w.a.answer = approvals.Decision{Allowed: true}
			w.want(name, a, false)
			change := w.b.calls[len(w.b.calls)-1]
			w.a.answer, w.b.calls = approvals.Decision{Outcome: domain.DecisionDeny}, nil
			w.want(name, a, true, "The user did not allow this")
			if slices.Contains(w.b.calls, change) {
				t.Errorf("%s: %s without a yes", name, change)
			}
		}
	}
}
