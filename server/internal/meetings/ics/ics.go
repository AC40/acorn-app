// Package ics reads calendar addresses (iCalendar, RFC 5545): the events of
// a stretch of time, with repeating ones written out.
package ics

import (
	"errors"
	"slices"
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

type raw struct {
	Event
	seconds  time.Duration // length
	rule     string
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
	var all []raw
	var cur *raw
	var end time.Time
	var stack []string
	zones := map[string]*time.Location{}
	zoneName, zoneOffset, zoneStd := "", "", false
	for _, l := range unfold(data) {
		p, ok := parseLine(l)
		if !ok {
			continue
		}
		switch p.name {
		case "BEGIN":
			stack = append(stack, strings.ToUpper(p.value))
			switch strings.ToUpper(p.value) {
			case "VEVENT":
				cur, end = &raw{seconds: -1}, time.Time{}
			case "VTIMEZONE":
				zoneName, zoneOffset = "", ""
			case "STANDARD":
				zoneStd = true
			}
			continue
		case "END":
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
			switch strings.ToUpper(p.value) {
			case "VEVENT":
				if cur != nil && !cur.Start.IsZero() {
					switch {
					case !end.IsZero() && !end.Before(cur.Start):
						cur.seconds = end.Sub(cur.Start)
					case cur.seconds < 0 && cur.AllDay:
						cur.seconds = 24 * time.Hour
					case cur.seconds < 0:
						cur.seconds = 0
					}
					all = append(all, *cur)
				}
				cur = nil
			case "STANDARD":
				zoneStd = false
			case "VTIMEZONE":
				if zoneName != "" && zones[zoneName] == nil {
					zones[zoneName] = findZone(zoneName, zoneOffset, loc)
				}
			}
			continue
		}
		in := ""
		if len(stack) > 0 {
			in = stack[len(stack)-1]
		}
		switch in {
		case "VCALENDAR":
			switch p.name {
			case "X-WR-CALNAME", "NAME":
				name = strings.TrimSpace(unescape.Replace(p.value))
			case "X-WR-TIMEZONE":
				loc = findZone(p.value, "", loc)
			}
		case "VTIMEZONE":
			if p.name == "TZID" {
				zoneName = p.value
			}
		case "STANDARD":
			if zoneStd && p.name == "TZOFFSETTO" {
				zoneOffset = p.value
			}
		case "VEVENT":
			if cur == nil {
				continue
			}
			when := func(v string) (time.Time, bool, bool) {
				z := loc
				if id := p.params["TZID"]; id != "" {
					if z = zones[id]; z == nil {
						z = findZone(id, "", loc)
						zones[id] = z
					}
				}
				return parseTime(v, z)
			}
			switch p.name {
			case "UID":
				cur.UID = p.value
			case "SUMMARY":
				cur.Title = strings.TrimSpace(unescape.Replace(p.value))
			case "LOCATION":
				cur.Location = strings.TrimSpace(unescape.Replace(p.value))
			case "DESCRIPTION":
				cur.Notes = unescape.Replace(p.value)
			case "URL", "X-GOOGLE-CONFERENCE", "X-MICROSOFT-SKYPETEAMSMEETINGURL", "X-MICROSOFT-ONLINEMEETINGCONFLINK", "CONFERENCE":
				if v := unescape.Replace(p.value); strings.HasPrefix(strings.ToLower(v), "http") {
					cur.URL = strings.TrimSpace(cur.URL + " " + v)
				}
			case "STATUS":
				cur.Cancelled = strings.EqualFold(p.value, "CANCELLED")
			case "ORGANIZER":
				cur.Organizer = person(p)
			case "ATTENDEE":
				if !strings.EqualFold(p.params["CUTYPE"], "RESOURCE") && !strings.EqualFold(p.params["CUTYPE"], "ROOM") {
					if who := person(p); who != "" && len(cur.People) < 200 {
						cur.People = append(cur.People, who)
					}
				}
			case "DTSTART":
				if t, day, ok := when(p.value); ok {
					cur.Start, cur.AllDay = t, day
				}
			case "DTEND":
				if t, _, ok := when(p.value); ok {
					end = t
				}
			case "DURATION":
				if d, ok := parseDuration(p.value); ok {
					cur.seconds = d
				}
			case "RRULE":
				cur.rule = p.value
			case "EXDATE", "RDATE":
				for _, v := range strings.Split(p.value, ",") {
					v, _, _ = strings.Cut(v, "/")
					if t, _, ok := when(v); ok {
						if p.name == "EXDATE" {
							cur.except = append(cur.except, t)
						} else {
							cur.extra = append(cur.extra, t)
						}
					}
				}
			case "RECURRENCE-ID":
				if t, _, ok := when(p.value); ok {
					cur.instance = t
				}
			}
		}
	}
	// A changed date of a repeating event replaces the one it comes from.
	changed := map[string][]time.Time{}
	for _, r := range all {
		if !r.instance.IsZero() {
			changed[r.UID] = append(changed[r.UID], r.instance)
		}
	}
	add := func(r raw, start time.Time, id string) {
		e := r.Event
		e.Start, e.End, e.ID = start, start.Add(r.seconds), id
		if r.AllDay { // days, also over a change of the clock
			e.End = start.AddDate(0, 0, int((r.seconds+12*time.Hour)/(24*time.Hour)))
		}
		if e.Start.Before(until) && (e.End.After(from) || e.Start.Equal(e.End) && !e.Start.Before(from)) {
			out = append(out, e)
		}
	}
	for _, r := range all {
		if !r.instance.IsZero() {
			add(r, r.Start, r.UID+"@"+strconv.FormatInt(r.instance.Unix(), 10))
			continue
		}
		if r.rule == "" && len(r.extra) == 0 {
			add(r, r.Start, r.UID)
			continue
		}
		starts := append(repeat(r.Start, r.rule, from.Add(-r.seconds-25*time.Hour), until), r.extra...)
		gone := append(slices.Clone(r.except), changed[r.UID]...)
		seen := map[int64]bool{}
		for _, t := range starts {
			if seen[t.Unix()] || slices.ContainsFunc(gone, func(x time.Time) bool { return x.Equal(t) }) {
				continue
			}
			seen[t.Unix()] = true
			add(r, t, r.UID+"@"+strconv.FormatInt(t.Unix(), 10))
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Start.Before(out[j].Start) })
	return name, out, nil
}

func person(p prop) string {
	if n := strings.TrimSpace(p.params["CN"]); n != "" {
		return n
	}
	v := p.value
	if len(v) > 7 && strings.EqualFold(v[:7], "mailto:") {
		return v[7:]
	}
	return ""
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

func parseDuration(v string) (time.Duration, bool) {
	v = strings.ToUpper(strings.TrimSpace(v))
	neg := strings.HasPrefix(v, "-")
	v = strings.TrimLeft(v, "+-")
	if !strings.HasPrefix(v, "P") {
		return 0, false
	}
	var d time.Duration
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
	return d, !neg
}

// findZone returns the time zone with a name: an IANA one, or one of
// Windows, or a fixed offset.
func findZone(id, offset string, def *time.Location) *time.Location {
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
	if len(offset) >= 5 {
		h, err1 := strconv.Atoi(offset[1:3])
		m, err2 := strconv.Atoi(offset[3:5])
		if err1 == nil && err2 == nil {
			s := h*3600 + m*60
			if offset[0] == '-' {
				s = -s
			}
			return time.FixedZone(id, s)
		}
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
	"SA Pacific Standard Time": "America/Bogota",
}
