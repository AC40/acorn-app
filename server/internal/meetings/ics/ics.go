// Package ics reads calendar addresses (iCalendar, RFC 5545): the events of
// a stretch of time, with repeating ones written out.
package ics

import (
	"errors"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Event is one date.
type Event struct {
	// UID names the event, ID this date of it.
	UID, ID    string
	Title      string
	Start, End time.Time
	AllDay     bool
	Location   string
	Notes      string
	URL        string
	Organizer  string
	// People are the invited (names, else addresses).
	People    []string
	Cancelled bool

	// Instance is when the rule of a repeating event had this date: a day
	// (20260305) or a moment (20260305T140000Z). It stays when the date is
	// moved. "" = the event does not repeat.
	Instance      string
	Rule          string // RRULE
	OrganizerMail string
	Attendees     []Person // all of People, with their answers
	Tentative     bool
	Free          bool  // the time does not count as busy
	Alarms        []int // minutes before the start
}

// Person is one who is invited.
type Person struct {
	Name, Mail string
	// Answer is the PARTSTAT, like "ACCEPTED".
	Answer string
}

type prop struct {
	name   string
	params map[string]string
	value  string
}

// unfold joins lines that were folded.
func unfold(data string) []string {
	data = strings.ReplaceAll(strings.ReplaceAll(data, "\r\n", "\n"), "\r", "\n")
	data = strings.NewReplacer("\n ", "", "\n\t", "").Replace(data)
	return strings.Split(data, "\n")
}

func parseLine(l string) (prop, bool) {
	p := prop{params: map[string]string{}}
	quoted, end := false, -1
	for i := 0; i < len(l); i++ {
		if l[i] == '"' {
			quoted = !quoted
		} else if l[i] == ':' && !quoted {
			end = i
			break
		}
	}
	if end < 0 {
		return p, false
	}
	head := l[:end]
	p.value = l[end+1:]
	var parts []string
	quoted, from := false, 0
	for i := 0; i < len(head); i++ {
		if head[i] == '"' {
			quoted = !quoted
		} else if head[i] == ';' && !quoted {
			parts = append(parts, head[from:i])
			from = i + 1
		}
	}
	parts = append(parts, head[from:])
	p.name = strings.ToUpper(strings.TrimSpace(parts[0]))
	for _, x := range parts[1:] {
		k, v, _ := strings.Cut(x, "=")
		p.params[strings.ToUpper(k)] = strings.Trim(v, `"`)
	}
	return p, p.name != ""
}

var unescape = strings.NewReplacer(`\n`, "\n", `\N`, "\n", `\,`, ",", `\;`, ";", `\\`, `\`)

// raw is an event as the calendar has it, before it is written out.
type raw struct {
	Event
	until    time.Time     // DTEND
	length   time.Duration // DURATION, negative when there is none
	except   []time.Time
	extra    []time.Time
	instance time.Time // RECURRENCE-ID
}

// ErrNotCalendar: the data is something else, for example a web page.
var ErrNotCalendar = errors.New("this is not a calendar")

// Parse returns the dates that touch [from, until), by time. Times without a
// zone are read in loc.
func Parse(data string, from, until time.Time, loc *time.Location) (name string, out []Event, err error) {
	if !strings.Contains(data[:min(len(data), 2000)], "BEGIN:VCALENDAR") {
		return "", nil, ErrNotCalendar
	}
	calendars, _ := parseTree(data)
	if len(calendars) == 0 {
		return "", nil, ErrNotCalendar
	}
	var events []raw
	for _, c := range calendars {
		o := newObject(c, loc, time.Time{})
		if name == "" {
			name = c.label()
		}
		for _, part := range o.events() {
			if e := o.read(part); !e.Start.IsZero() {
				events = append(events, e)
			}
		}
	}
	return name, writeOut(events, from, until), nil
}

// label is what the owner calls the calendar.
func (c *comp) label() string {
	for _, key := range []string{"X-WR-CALNAME", "NAME"} {
		if p, ok := c.prop(key); ok {
			return strings.TrimSpace(unescape.Replace(p.value))
		}
	}
	return ""
}

func (o object) read(part *comp) raw {
	e := raw{length: -1}
	for _, l := range part.lines {
		if p, ok := parseLine(l); ok {
			e.read(p, func(v string) (time.Time, bool, bool) { return parseTime(v, o.zone(p)) })
		}
	}
	for _, alarm := range part.parts("VALARM") {
		p, ok := alarm.prop("TRIGGER")
		if !ok || strings.EqualFold(p.params["RELATED"], "END") {
			continue
		}
		// Only an alert before the start, or at it.
		if d, before, ok := parseDuration(p.value); ok && (before || d == 0) {
			e.Alarms = append(e.Alarms, int(d/time.Minute))
		}
	}
	e.setLength()
	return e
}

// read takes one property. when reads a time in the zone of the property and
// says whether it is a whole day.
func (e *raw) read(p prop, when func(string) (t time.Time, day, ok bool)) {
	switch p.name {
	case "UID":
		e.UID = p.value
	case "SUMMARY":
		e.Title = strings.TrimSpace(unescape.Replace(p.value))
	case "LOCATION":
		e.Location = strings.TrimSpace(unescape.Replace(p.value))
	case "DESCRIPTION":
		e.Notes = unescape.Replace(p.value)
	case "URL", "X-GOOGLE-CONFERENCE", "X-MICROSOFT-SKYPETEAMSMEETINGURL", "X-MICROSOFT-ONLINEMEETINGCONFLINK", "CONFERENCE":
		if v := unescape.Replace(p.value); strings.HasPrefix(strings.ToLower(v), "http") {
			e.URL = strings.TrimSpace(e.URL + " " + v)
		}
	case "STATUS":
		e.Cancelled, e.Tentative = strings.EqualFold(p.value, "CANCELLED"), strings.EqualFold(p.value, "TENTATIVE")
	case "TRANSP":
		e.Free = strings.EqualFold(p.value, "TRANSPARENT")
	case "ORGANIZER":
		e.Organizer, e.OrganizerMail = person(p), mailOf(p)
	case "ATTENDEE":
		if kind := strings.ToUpper(p.params["CUTYPE"]); kind == "RESOURCE" || kind == "ROOM" {
			return
		}
		if who := person(p); who != "" && len(e.People) < 200 {
			e.People = append(e.People, who)
			e.Attendees = append(e.Attendees, Person{strings.TrimSpace(p.params["CN"]), mailOf(p), strings.ToUpper(p.params["PARTSTAT"])})
		}
	case "DTSTART":
		if t, day, ok := when(p.value); ok {
			e.Start, e.AllDay = t, day
		}
	case "DTEND":
		if t, _, ok := when(p.value); ok {
			e.until = t
		}
	case "DURATION":
		if d, before, ok := parseDuration(p.value); ok && !before {
			e.length = d
		}
	case "RRULE":
		e.Rule = p.value
	case "EXDATE":
		e.except = append(e.except, times(p.value, when)...)
	case "RDATE":
		e.extra = append(e.extra, times(p.value, when)...)
	case "RECURRENCE-ID":
		if t, _, ok := when(p.value); ok {
			e.instance = t
		}
	}
}

// times reads a list of times. Of a period ("start/end") the start counts.
func times(list string, when func(string) (time.Time, bool, bool)) (out []time.Time) {
	for _, v := range strings.Split(list, ",") {
		v, _, _ = strings.Cut(v, "/")
		if t, _, ok := when(v); ok {
			out = append(out, t)
		}
	}
	return out
}

// setLength settles how long the event is: until its end, else as long as it
// says, else a whole day or no time at all.
func (e *raw) setLength() {
	switch {
	case !e.until.IsZero() && !e.until.Before(e.Start):
		e.length = e.until.Sub(e.Start)
	case e.length >= 0:
	case e.AllDay:
		e.length = 24 * time.Hour
	default:
		e.length = 0
	}
}

// at is the event on one of its dates.
func (e *raw) at(start time.Time, id string) Event {
	out := e.Event
	out.Start, out.End, out.ID = start, start.Add(e.length), id
	if e.AllDay { // days, also over a change of the clock
		out.End = start.AddDate(0, 0, int((e.length+12*time.Hour)/(24*time.Hour)))
	}
	return out
}

// date is a repeating event on one of its dates. due is when its rule has the
// date, start when it takes place.
func (e *raw) date(due, start time.Time) Event {
	out := e.at(start, e.UID+"@"+strconv.FormatInt(due.Unix(), 10))
	out.Instance = instanceKey(due, e.AllDay)
	return out
}

// writeOut lists the dates of all events that touch [from, until), by time.
func writeOut(events []raw, from, until time.Time) (out []Event) {
	// A changed date of a repeating event replaces the one it comes from.
	changed := map[string][]time.Time{}
	for _, r := range events {
		if !r.instance.IsZero() {
			changed[r.UID] = append(changed[r.UID], r.instance)
		}
	}
	add := func(e Event) {
		if e.Start.Before(until) && (e.End.After(from) || e.Start.Equal(e.End) && !e.Start.Before(from)) {
			out = append(out, e)
		}
	}
	for _, r := range events {
		if !r.instance.IsZero() {
			add(r.date(r.instance, r.Start))
			continue
		}
		if r.Rule == "" && len(r.extra) == 0 {
			add(r.at(r.Start, r.UID))
			continue
		}
		starts := append(repeat(r.Start, r.Rule, from.Add(-r.length-25*time.Hour), until), r.extra...)
		seen := map[int64]bool{}
		for _, t := range append(r.except, changed[r.UID]...) { // those that are left out or replaced
			seen[t.Unix()] = true
		}
		for _, t := range starts {
			if seen[t.Unix()] {
				continue
			}
			seen[t.Unix()] = true
			add(r.date(t, t))
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Start.Before(out[j].Start) })
	return out
}

func person(p prop) string {
	if n := strings.TrimSpace(p.params["CN"]); n != "" {
		return n
	}
	return mailOf(p)
}

func mailOf(p prop) string {
	if v := p.value; len(v) > 7 && strings.EqualFold(v[:7], "mailto:") {
		return v[7:]
	}
	return ""
}

func instanceKey(t time.Time, day bool) string {
	if day {
		return t.Format("20060102")
	}
	return t.UTC().Format("20060102T150405Z")
}

func parseTime(v string, loc *time.Location) (t time.Time, day, ok bool) {
	v = strings.TrimSpace(v)
	var err error
	switch {
	case len(v) == 8:
		t, err = time.ParseInLocation("20060102", v, loc)
		return t, true, err == nil
	case strings.HasSuffix(v, "Z"):
		t, err = time.Parse("20060102T150405Z", v)
	default:
		t, err = time.ParseInLocation("20060102T150405", v, loc)
	}
	return t, false, err == nil
}

// parseDuration reads "PT15M". before is true for one with a minus.
func parseDuration(v string) (d time.Duration, before, ok bool) {
	v = strings.ToUpper(strings.TrimSpace(v))
	before = strings.HasPrefix(v, "-")
	v = strings.TrimLeft(v, "+-")
	if !strings.HasPrefix(v, "P") {
		return 0, false, false
	}
	n := 0
	for _, c := range v[1:] {
		switch {
		case c >= '0' && c <= '9':
			n = n*10 + int(c-'0')
			continue
		case c == 'W':
			d += time.Duration(n) * 7 * 24 * time.Hour
		case c == 'D':
			d += time.Duration(n) * 24 * time.Hour
		case c == 'H':
			d += time.Duration(n) * time.Hour
		case c == 'M':
			d += time.Duration(n) * time.Minute
		case c == 'S':
			d += time.Duration(n) * time.Second
		}
		n = 0
	}
	return d, before, true
}

// findZone returns the time zone with a name: an IANA one, or one of
// Windows, or the one that the rules of the calendar describe.
func findZone(id string, rules *zoneRules, def *time.Location) *time.Location {
	id = strings.TrimSpace(id)
	name := strings.TrimPrefix(id, "/")
	for range 4 { // "/freeassociation.sourceforge.net/Europe/Berlin"
		if name != "" && name != "Local" {
			if l, err := time.LoadLocation(name); err == nil {
				return l
			}
		}
		_, rest, ok := strings.Cut(name, "/")
		if !ok {
			break
		}
		name = rest
	}
	if w := windowsZones[id]; w != "" {
		if l, err := time.LoadLocation(w); err == nil {
			return l
		}
	}
	if l := rules.location(id); l != nil {
		return l
	}
	return def
}

var windowsZones = map[string]string{
	"UTC": "UTC", "GMT Standard Time": "Europe/London", "Greenwich Standard Time": "Atlantic/Reykjavik",
	"W. Europe Standard Time": "Europe/Berlin", "Central Europe Standard Time": "Europe/Budapest", "Romance Standard Time": "Europe/Paris",
	"Central European Standard Time": "Europe/Warsaw", "E. Europe Standard Time": "Europe/Chisinau", "FLE Standard Time": "Europe/Kiev",
	"GTB Standard Time": "Europe/Bucharest", "Turkey Standard Time": "Europe/Istanbul", "Russian Standard Time": "Europe/Moscow",
	"Israel Standard Time": "Asia/Jerusalem", "Egypt Standard Time": "Africa/Cairo", "South Africa Standard Time": "Africa/Johannesburg",
	"Arabian Standard Time": "Asia/Dubai", "Arab Standard Time": "Asia/Riyadh", "Pakistan Standard Time": "Asia/Karachi", "India Standard Time": "Asia/Kolkata",
	"SE Asia Standard Time": "Asia/Bangkok", "China Standard Time": "Asia/Shanghai", "Singapore Standard Time": "Asia/Singapore",
	"W. Australia Standard Time": "Australia/Perth", "Tokyo Standard Time": "Asia/Tokyo", "Korea Standard Time": "Asia/Seoul",
	"AUS Eastern Standard Time": "Australia/Sydney", "E. Australia Standard Time": "Australia/Brisbane", "New Zealand Standard Time": "Pacific/Auckland",
	"Eastern Standard Time": "America/New_York", "US Eastern Standard Time": "America/Indianapolis", "Central Standard Time": "America/Chicago",
	"Central Standard Time (Mexico)": "America/Mexico_City", "Mountain Standard Time": "America/Denver", "US Mountain Standard Time": "America/Phoenix",
	"Pacific Standard Time": "America/Los_Angeles", "Alaskan Standard Time": "America/Anchorage", "Hawaiian Standard Time": "Pacific/Honolulu",
	"Atlantic Standard Time": "America/Halifax", "E. South America Standard Time": "America/Sao_Paulo", "Argentina Standard Time": "America/Buenos_Aires",
	"SA Pacific Standard Time": "America/Bogota", "SA Western Standard Time": "America/La_Paz", "SA Eastern Standard Time": "America/Cayenne",
	"Pacific SA Standard Time": "America/Santiago", "Venezuela Standard Time": "America/Caracas", "Paraguay Standard Time": "America/Asuncion",
	"Montevideo Standard Time": "America/Montevideo", "Newfoundland Standard Time": "America/St_Johns", "Greenland Standard Time": "America/Nuuk",
	"Azores Standard Time": "Atlantic/Azores", "Cape Verde Standard Time": "Atlantic/Cape_Verde", "Canada Central Standard Time": "America/Regina",
	"Central America Standard Time": "America/Guatemala", "Eastern Standard Time (Mexico)": "America/Cancun", "Mountain Standard Time (Mexico)": "America/Mazatlan",
	"Pacific Standard Time (Mexico)": "America/Tijuana", "Cuba Standard Time": "America/Havana", "Haiti Standard Time": "America/Port-au-Prince",
	"Morocco Standard Time": "Africa/Casablanca", "W. Central Africa Standard Time": "Africa/Lagos", "E. Africa Standard Time": "Africa/Nairobi",
	"Namibia Standard Time": "Africa/Windhoek", "Libya Standard Time": "Africa/Tripoli", "Kaliningrad Standard Time": "Europe/Kaliningrad",
	"Belarus Standard Time": "Europe/Minsk", "Jordan Standard Time": "Asia/Amman", "Middle East Standard Time": "Asia/Beirut", "Syria Standard Time": "Asia/Damascus",
	"Arabic Standard Time": "Asia/Baghdad", "Iran Standard Time": "Asia/Tehran", "Azerbaijan Standard Time": "Asia/Baku", "Georgian Standard Time": "Asia/Tbilisi",
	"Caucasus Standard Time": "Asia/Yerevan", "Afghanistan Standard Time": "Asia/Kabul", "West Asia Standard Time": "Asia/Tashkent", "Ekaterinburg Standard Time": "Asia/Yekaterinburg",
	"Sri Lanka Standard Time": "Asia/Colombo", "Nepal Standard Time": "Asia/Kathmandu", "Bangladesh Standard Time": "Asia/Dhaka", "Myanmar Standard Time": "Asia/Yangon",
	"N. Central Asia Standard Time": "Asia/Novosibirsk", "North Asia Standard Time": "Asia/Krasnoyarsk", "Taipei Standard Time": "Asia/Taipei", "Ulaanbaatar Standard Time": "Asia/Ulaanbaatar",
	"Cen. Australia Standard Time": "Australia/Adelaide", "AUS Central Standard Time": "Australia/Darwin", "Tasmania Standard Time": "Australia/Hobart",
	"Vladivostok Standard Time": "Asia/Vladivostok", "Central Pacific Standard Time": "Pacific/Guadalcanal", "Fiji Standard Time": "Pacific/Fiji",
	"Tonga Standard Time": "Pacific/Tongatapu", "Samoa Standard Time": "Pacific/Apia", "Dateline Standard Time": "Etc/GMT+12",
}
