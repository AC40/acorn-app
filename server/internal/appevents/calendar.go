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

const CalendarWindow = 60 * 24 * time.Hour

type Appointment struct {
	ID         string
	Series     string
	Title      string
	Calendar   string
	Place      string
	Notes      string
	URL        string
	Organizer  string
	Attendees  []string
	Start, End time.Time
	AllDay     bool
	When       string
	People     []string
	MyAnswer   string
	Cancelled  bool
	Twin       bool
}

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

type CalendarMemory struct {
	Devices map[string]*DeviceMemory `json:"devices,omitempty"`
	Told    map[string]time.Time     `json:"told,omitempty"`
}

type DeviceMemory struct {
	Until time.Time       `json:"until"`
	Dates map[string]Date `json:"dates"`
}

type Date struct {
	Hash   string    `json:"hash"`
	Start  time.Time `json:"start"`
	Series string    `json:"series,omitempty"`
}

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
	for k, d := range m.Devices {
		if d.Until.Before(now) {
			delete(m.Devices, k)
		}
	}
	old := m.Devices[device]
	next := &DeviceMemory{Until: until, Dates: map[string]Date{}}
	if old != nil {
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
	known := map[string]bool{}
	if old != nil {
		for id, d := range old.Dates {
			known[cmp.Or(d.Series, seriesOf(id))] = true
		}
	}
	done := map[string]bool{}
	for _, a := range list {
		h := a.hash()
		was, seen := next.Dates[a.ID]
		next.Dates[a.ID] = Date{Hash: h, Start: a.Start, Series: a.Series}
		if a.Twin {
			continue
		}
		a.Series = a.SeriesID()
		if lead > 0 && !a.AllDay && a.Start.After(now) && !a.Start.After(now.Add(lead)) {
			tell("event.starts_soon", "soon|"+a.Title+"|"+a.Start.UTC().Format(time.RFC3339), a, a.Start.Add(time.Hour))
		}
		if old == nil || done[a.Series] {
			continue
		}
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

func Preview(list []Appointment, name string) (out []Event) {
	for _, a := range list {
		out = append(out, a.event(name, a.Start))
	}
	return out
}

func (a Appointment) SeriesID() string {
	return cmp.Or(a.Series, seriesOf(a.ID))
}

func seriesOf(id string) string {
	i := strings.LastIndexByte(id, '@')
	if i < 0 || i == len(id)-1 || strings.Trim(id[i+1:], "0123456789") != "" {
		return id
	}
	return id[:i]
}

func fields(kv ...string) map[string][]string {
	m := map[string][]string{}
	for i := 0; i+1 < len(kv); i += 2 {
		if kv[i+1] != "" {
			m[kv[i]] = []string{kv[i+1]}
		}
	}
	return m
}
