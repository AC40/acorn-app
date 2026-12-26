package appevents

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"time"
)

// CalendarWindow is how far ahead a calendar is watched.
const CalendarWindow = 60 * 24 * time.Hour

// Appointment is a date in a calendar as a device gives it.
type Appointment struct {
	ID string
	// Series is the same for all dates of a repeating event. "": the ID
	// says it ("id@seconds"), or the event does not repeat.
	Series   string
	Title    string
	Calendar string
	Place    string
	Notes    string
	URL      string
	// Organizer and Attendees are names or addresses.
	Organizer  string
	Attendees  []string
	Start, End time.Time
	AllDay     bool
	// When is the time in words, in the user's time zone.
	When string
	// People are the invited, each once. MyAnswer is what the user answered
	// (accepted, declined, tentative, ""). A changed answer is not a change
	// of the event, so these are not in hash.
	People    []string
	MyAnswer  string
	Cancelled bool
	// Twin: another place that answered has this date too. It is remembered,
	// because that place may be silent next time, but not told.
	Twin bool
}

// PlaceDates are the dates that one place gave: a device or a calendar
// account.
type PlaceDates struct {
	Place string
	Dates []Appointment
}

func (a Appointment) hash() string {
	people := slices.Clone(a.Attendees)
	slices.Sort(people)
	h := sha256.Sum256([]byte(strings.Join([]string{a.Title, a.Calendar, a.Place, a.Notes, a.URL, a.Start.UTC().String(), a.End.UTC().String(),
		fmt.Sprint(a.AllDay), strings.Join(people, "\x01")}, "\x00")))
	return hex.EncodeToString(h[:8])
}

func (a Appointment) event(name string, at time.Time) Event {
	var b strings.Builder
	line := func(label, v string) {
		if v = strings.TrimSpace(v); v != "" {
			b.WriteString(label + ": " + v + "\n")
		}
	}
	line("When", a.When)
	line("Calendar", a.Calendar)
	line("Place", a.Place)
	line("Organizer", a.Organizer)
	line("Attendees", strings.Join(a.Attendees, ", "))
	line("Notes", a.Notes)
	title := cmp.Or(strings.TrimSpace(a.Title), "(no title)")
	e := Event{Source: Calendar, Name: name, At: at, Title: title, URL: a.URL, Actor: a.Organizer, Text: strings.TrimSpace(b.String()),
		Fields: fields("calendar", a.Calendar, "title", a.Title, "location", a.Place)}
	if len(a.Attendees) > 0 {
		e.Fields["attendee"] = a.Attendees
	}
	return e
}

// CalendarMemory is what a calendar trigger remembers. It is kept as JSON.
// Each device and each calendar account has its own part: they name the same
// event differently, and any of them can answer a check.
type CalendarMemory struct {
	Devices map[string]*DeviceMemory `json:"devices,omitempty"`
	// Told has what was told already, by any device, until the time when it
	// can be forgotten.
	Told map[string]time.Time `json:"told,omitempty"`
}

// DeviceMemory is the state of the calendar at the last check of a device.
type DeviceMemory struct {
	// Until is how far the last check looked. What starts later is not new.
	Until time.Time       `json:"until"`
	Dates map[string]Date `json:"dates"`
}

// Date is one known date.
type Date struct {
	Hash   string    `json:"hash"`
	Start  time.Time `json:"start"`
	Series string    `json:"series,omitempty"` // as in Appointment
}

// Take compares the dates a device has between now and until with those of
// its last check and returns what is new, what changed and what starts
// within lead (0 = that does not matter). The first check of a device only
// remembers, but it does tell what starts soon.
func (m *CalendarMemory) Take(device string, list []Appointment, now, until time.Time, lead time.Duration) []Event {
	if m.Devices == nil {
		m.Devices = map[string]*DeviceMemory{}
	}
	if m.Told == nil {
		m.Told = map[string]time.Time{}
	}
	for k, t := range m.Told {
		if t.Before(now) {
			delete(m.Told, k)
		}
	}
	for k, d := range m.Devices { // all it knows is past: a place that is gone
		if d.Until.Before(now) {
			delete(m.Devices, k)
		}
	}
	old := m.Devices[device]
	next := &DeviceMemory{Until: until, Dates: map[string]Date{}}
	if old != nil {
		// A date that is missing stays known: a calendar that is still
		// loading would bring it back as new.
		for id, d := range old.Dates {
			if d.Start.After(now.Add(-24 * time.Hour)) {
				next.Dates[id] = d
			}
		}
	}
	list = slices.Clone(list)
	slices.SortStableFunc(list, func(a, b Appointment) int { return a.Start.Compare(b.Start) })
	var out []Event
	tell := func(name, key string, a Appointment, keep time.Time) {
		if _, told := m.Told[key]; told {
			return
		}
		m.Told[key] = keep
		e := a.event(name, now)
		e.Key = "calendar:" + key
		out = append(out, e)
	}
	known := map[string]bool{} // series that were there before
	if old != nil {
		for id, d := range old.Dates {
			known[cmp.Or(d.Series, seriesOf(id))] = true
		}
	}
	done := map[string]bool{} // a series is told once in a check
	for _, a := range list {
		h := a.hash()
		was, seen := next.Dates[a.ID]
		next.Dates[a.ID] = Date{Hash: h, Start: a.Start, Series: a.Series}
		if a.Twin {
			continue
		}
		a.Series = cmp.Or(a.Series, seriesOf(a.ID))
		if lead > 0 && !a.AllDay && a.Start.After(now) && !a.Start.After(now.Add(lead)) {
			tell("event.starts_soon", "soon|"+a.Title+"|"+a.Start.UTC().Format(time.RFC3339), a, a.Start.Add(time.Hour))
		}
		if old == nil || done[a.Series] {
			continue
		}
		// The words and the time name an event on every device.
		same := a.Title + "|" + a.Start.UTC().Format(time.RFC3339) + "|" + a.Calendar
		keep := now.Add(CalendarWindow)
		switch {
		case !seen && !known[a.Series] && a.Start.Before(old.Until):
			done[a.Series] = true
			tell("event.created", "created|"+same, a, keep)
		case seen && was.Hash != h:
			done[a.Series] = true
			tell("event.changed", "changed|"+same+"|"+h, a, keep)
		}
	}
	m.Devices[device] = next
	return out
}

// Preview makes events of dates, to show what a trigger would meet.
func Preview(list []Appointment, name string) (out []Event) {
	for _, a := range list {
		out = append(out, a.event(name, a.Start))
	}
	return out
}

// seriesOf cuts the date from the id of a repeating event ("id@seconds").
func seriesOf(id string) string {
	i := strings.LastIndexByte(id, '@')
	if i < 0 || i == len(id)-1 || strings.Trim(id[i+1:], "0123456789") != "" {
		return id
	}
	return id[:i]
}
