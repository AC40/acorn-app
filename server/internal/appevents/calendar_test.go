package appevents

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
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
		raw, _ := json.Marshal(m) // as after a restart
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

	// A new event, and a new weekly one that counts once.
	fresh := date("b", "Lunch", t0.Add(24*time.Hour))
	var weekly []Appointment
	for i := range 8 {
		at := t0.Add(time.Duration(i*7+3) * 24 * time.Hour)
		weekly = append(weekly, date(fmt.Sprintf("w@%d", at.Unix()), "Yoga", at))
	}
	all := append([]Appointment{old, soon, fresh}, weekly...)
	check("mac", "created Lunch, created Yoga", all...)
	check("mac", "", all...)

	// The whole series moves to another place: one change.
	for i := range weekly {
		all[3+i].Place = "Gym"
	}
	all[2].Start = all[2].Start.Add(time.Hour)
	check("mac", "changed Lunch, changed Yoga", all...)

	// The calendar was still loading, then it is all back.
	check("mac", "")
	check("mac", "", all...)

	// The phone answers instead. It has other ids and tells nothing twice.
	phone := []Appointment{date("p1", "Old", old.Start)}
	check("phone", "", phone...)
	both := date("p2", "Dentist", t0.Add(72*time.Hour))
	check("phone", "created Dentist", append(phone, both)...)
	both.ID = "c"
	check("mac", "", append(all, both)...)

	// Days later the window reaches further: nothing there is new.
	now = t0.Add(5 * 24 * time.Hour)
	far := date("f", "Conference", now.Add(CalendarWindow-24*time.Hour))
	more := date(fmt.Sprintf("w@%d", now.Add(CalendarWindow-time.Hour).Unix()), "Yoga", now.Add(CalendarWindow-time.Hour))
	check("mac", "", append(append([]Appointment{}, all[4:]...), far, more)...)
}

func TestCalendarEventText(t *testing.T) {
	e := Appointment{Title: "Review", Calendar: "Work", Place: "Room 4", Attendees: []string{"Anna", "anna@example.com"}, When: "Tue 22 Dec, 15:00"}.event("event.created", time.Now())
	if !e.Matches([]string{"event.created"}, []Filter{{"attendee", "", []string{"anna@example.com"}}, {"title", OpContains, []string{"rev"}}, {"location", "", []string{"room 4"}}}) {
		t.Fatalf("%+v", e.Fields)
	}
	if !strings.Contains(e.Text, "When: Tue 22 Dec, 15:00") || strings.Contains(e.Text, "Notes") {
		t.Fatalf("%q", e.Text)
	}
	if seriesOf("x@y.com") != "x@y.com" || seriesOf("x@17") != "x" || seriesOf("x@") != "x@" {
		t.Fatal("series")
	}
}
