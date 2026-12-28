package appevents

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"acorn/internal/domain"
)

func TestCalendarMemory(t *testing.T) {
	t0 := time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)
	date := func(id, title string, start time.Time) Appointment {
		return Appointment{ID: id, Title: title, Calendar: "Work", Start: start, End: start.Add(time.Hour)}
	}
	var m CalendarMemory
	now := t0
	check := func(device, want string, list ...Appointment) {
		t.Helper()
		raw, _ := json.Marshal(m)
		m = CalendarMemory{}
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, e := range m.Take(device, list, now, now.Add(CalendarWindow), 15*time.Minute) {
			got = append(got, strings.TrimPrefix(e.Name, "event.")+" "+e.Title)
		}
		if s := strings.Join(got, ", "); s != want {
			t.Fatalf("got %q, want %q", s, want)
		}
	}
	old, soon := date("a", "Old", t0.Add(48*time.Hour)), date("s", "Stand-up", t0.Add(10*time.Minute))
	check("mac", "starts_soon Stand-up", old, soon)
	check("mac", "", old, soon)

	fresh := date("b", "Lunch", t0.Add(24*time.Hour))
	var weekly []Appointment
	for i := range 8 {
		at := t0.Add(time.Duration(i*7+3) * 24 * time.Hour)
		weekly = append(weekly, date(fmt.Sprintf("w@%d", at.Unix()), "Yoga", at))
	}
	all := append([]Appointment{old, soon, fresh}, weekly...)
	check("mac", "created Lunch, created Yoga", all...)
	check("mac", "", all...)

	for i := range weekly {
		all[3+i].Place = "Gym"
	}
	all[2].Start = all[2].Start.Add(time.Hour)
	check("mac", "changed Lunch, changed Yoga", all...)

	check("mac", "")
	check("mac", "", all...)

	phone := []Appointment{date("p1", "Old", old.Start)}
	check("phone", "", phone...)
	both := date("p2", "Dentist", t0.Add(72*time.Hour))
	check("phone", "created Dentist", append(phone, both)...)
	both.ID = "c"
	check("mac", "", append(all, both)...)

	now = t0.Add(5 * 24 * time.Hour)
	far := date("f", "Conference", now.Add(CalendarWindow-24*time.Hour))
	more := date(fmt.Sprintf("w@%d", now.Add(CalendarWindow-time.Hour).Unix()), "Yoga", now.Add(CalendarWindow-time.Hour))
	check("mac", "", append(append([]Appointment{}, all[4:]...), far, more)...)
}

func TestCalendarEventText(t *testing.T) {
	e := Appointment{Title: "Review", Calendar: "Work", Place: "Room 4", Attendees: []string{"Anna", "anna@example.com"}, When: "Tue 22 Dec, 15:00"}.event("event.created", time.Now())
	if !e.Matches([]string{"event.created"}, []domain.Filter{{Field: "attendee", Values: []string{"anna@example.com"}}, {Field: "title", Op: domain.OpContains, Values: []string{"rev"}}, {Field: "location", Values: []string{"room 4"}}}) {
		t.Fatalf("%+v", e.Fields)
	}
	if !strings.Contains(e.Text, "When: Tue 22 Dec, 15:00") || strings.Contains(e.Text, "Notes") {
		t.Fatalf("%q", e.Text)
	}
	if seriesOf("x@y.com") != "x@y.com" || seriesOf("x@17") != "x" || seriesOf("x@") != "x@" {
		t.Fatal("series")
	}
}

func TestADateOfTwoPlacesIsToldOnce(t *testing.T) {
	now := time.Date(2026, 3, 4, 9, 0, 0, 0, time.UTC)
	until := now.Add(CalendarWindow)
	date := func(id, calendar string, twin bool) []Appointment {
		return []Appointment{{ID: id, Title: "Review", Calendar: calendar, Start: now.Add(24 * time.Hour), End: now.Add(25 * time.Hour), Twin: twin}}
	}
	var m CalendarMemory
	m.Take("account", nil, now, until, 0)
	m.Take("mac", nil, now, until, 0)
	if l := m.Take("account", date("a", "Work", false), now, until, 0); len(l) != 1 || l[0].Name != "event.created" {
		t.Fatal(l)
	}
	if l := m.Take("mac", date("b", "Work (Fastmail)", true), now, until, 0); len(l) != 0 {
		t.Fatal(l)
	}
	if l := m.Take("mac", date("b", "Work (Fastmail)", false), now, until, 0); len(l) != 0 {
		t.Fatal(l)
	}
}

func TestAnotherDateOfAKnownSeriesIsNotNew(t *testing.T) {
	now := time.Date(2026, 3, 4, 9, 0, 0, 0, time.UTC)
	until := now.Add(CalendarWindow)
	date := func(id, series string, day int) Appointment {
		return Appointment{ID: id, Series: series, Title: "Standup", Start: now.AddDate(0, 0, day), End: now.AddDate(0, 0, day).Add(time.Hour)}
	}
	var m CalendarMemory
	m.Take("account", []Appointment{date("x1", "x", 1)}, now, until, 0)
	if l := m.Take("account", []Appointment{date("x1", "x", 1), date("x2", "x", 2), date("y1", "y", 3), date("y2", "y", 4)}, now, until, 0); len(l) != 1 || !l[0].At.Equal(now) || m.Devices["account"].Dates["y2"].Series != "y" {
		t.Fatal(l)
	}
}

func TestAPlaceThatIsGoneIsForgotten(t *testing.T) {
	now := time.Date(2026, 3, 4, 9, 0, 0, 0, time.UTC)
	var m CalendarMemory
	m.Take("mac", nil, now, now.Add(CalendarWindow), 0)
	m.Take("account", nil, now, now.Add(CalendarWindow), 0)
	now = now.Add(CalendarWindow - time.Hour)
	if m.Take("mac", nil, now, now.Add(CalendarWindow), 0); m.Devices["account"] == nil {
		t.Fatal("too early")
	}
	now = now.Add(2 * time.Hour)
	if m.Take("mac", nil, now, now.Add(CalendarWindow), 0); m.Devices["account"] != nil || m.Devices["mac"] == nil {
		t.Fatal(m.Devices)
	}
}

func TestAnAnswerToAnInvitationIsNotAChangeOfTheEvent(t *testing.T) {
	now := time.Date(2026, 3, 4, 9, 0, 0, 0, time.UTC)
	until := now.Add(CalendarWindow)
	a := Appointment{ID: "a", Title: "Review", Start: now.Add(24 * time.Hour), End: now.Add(25 * time.Hour), People: []string{"Anna"}}
	var m CalendarMemory
	m.Take("mac", []Appointment{a}, now, until, 0)
	a.MyAnswer, a.People = "accepted", []string{"Anna", "Ben"}
	if l := m.Take("mac", []Appointment{a}, now, until, 0); len(l) != 0 {
		t.Fatal(l)
	}
	a.Place = "Room 4"
	if l := m.Take("mac", []Appointment{a}, now, until, 0); len(l) != 1 || l[0].Name != "event.changed" {
		t.Fatal(l)
	}
}
