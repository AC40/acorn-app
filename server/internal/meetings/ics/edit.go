package ics

import (
	"crypto/rand"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// This part changes a calendar object (RFC 4791: one event with all its
// changed dates). It works on the lines, so that what Acorn does not know
// stays as it was.

// ErrNoDate: the object does not have the date (any more).
var ErrNoDate = errors.New("this date is not there")

// Change is what to change; nil leaves a field as it is, "" removes it.
type Change struct {
	Title, Location, Notes, URL *string
	Alarms                      *[]int // minutes before the start
	Rule                        *Rule  // replaces how the event repeats
	When                        *When
}

// Rule is how an event is to repeat.
type Rule struct {
	Freq     string         // DAILY, WEEKLY, MONTHLY or YEARLY
	Interval int            // 2 is every second one; 0 is like 1
	Days     []time.Weekday // for WEEKLY; none is the day of the start
	// Last is midnight of the last day, for the user; zero is no last day.
	Last  time.Time
	Count int // 0 is no end by number
}

// text writes an RRULE. Its end must have the kind of the start: a day for an
// event of whole days, else a moment (RFC 5545, 3.3.10).
func (r Rule) text(wholeDays bool) string {
	s := "FREQ=" + r.Freq
	if r.Interval > 1 {
		s += ";INTERVAL=" + strconv.Itoa(r.Interval)
	}
	if len(r.Days) > 0 {
		var days []string
		for _, d := range r.Days {
			days = append(days, dayNames[d])
		}
		s += ";BYDAY=" + strings.Join(days, ",")
	}
	switch {
	case !r.Last.IsZero() && wholeDays:
		s += ";UNTIL=" + r.Last.Format("20060102")
	case !r.Last.IsZero():
		s += ";UNTIL=" + r.Last.AddDate(0, 0, 1).Add(-time.Second).UTC().Format("20060102T150405Z")
	case r.Count > 0:
		s += ";COUNT=" + strconv.Itoa(r.Count)
	}
	return s
}

// dayNames are the days in an RRULE, by time.Weekday.
var dayNames = []string{"SU", "MO", "TU", "WE", "TH", "FR", "SA"}

// When is a new time: moments, or for AllDay the first and the last day.
type When struct {
	AllDay     bool
	Start, End time.Time
	// Zone is used when the event has none of its own.
	Zone *time.Location
}

var escape = strings.NewReplacer(`\`, `\\`, ";", `\;`, ",", `\,`, "\r\n", `\n`, "\n", `\n`, "\r", `\n`)

// clean leaves out what no line may hold.
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if r < ' ' && r != '\n' && r != '\r' && r != '\t' || r == 0x7f {
			return -1
		}
		return r
	}, s)
}

// like writes a time in the form of another line: a day, UTC, or the clock of
// the same zone.
func like(name string, p prop, day bool, loc *time.Location, t time.Time) string {
	switch {
	case day:
		return name + ";VALUE=DATE:" + t.Format("20060102")
	case strings.HasSuffix(p.value, "Z"):
		return name + ":" + t.UTC().Format("20060102T150405Z")
	case p.params["TZID"] != "":
		return name + ";TZID=" + quote(p.params["TZID"]) + ":" + t.In(loc).Format("20060102T150405")
	}
	return name + ":" + t.In(loc).Format("20060102T150405")
}

func quote(v string) string {
	if strings.ContainsAny(v, ":;,") {
		return `"` + v + `"`
	}
	return v
}

// place sets start and end. An event keeps its own zone, so that a repeating
// one stays at the same time of day where it takes place.
func (o object) place(c *comp, w When) {
	old, _ := c.prop("DTSTART")
	loc := o.zone(old)
	c.drop("DTSTART", "DTEND", "DURATION")
	if w.AllDay {
		c.lines = append(c.lines, "DTSTART;VALUE=DATE:"+w.Start.Format("20060102"), "DTEND;VALUE=DATE:"+w.End.AddDate(0, 0, 1).Format("20060102"))
		return
	}
	p := old
	if old.params["TZID"] == "" {
		loc = w.Zone
		if loc == nil || loc == time.UTC || loc.String() == "UTC" || loc.String() == "Local" {
			p = prop{value: "Z"}
		} else {
			p = prop{params: map[string]string{"TZID": loc.String()}}
			o.addZone(loc, w.Start)
		}
	}
	c.lines = append(c.lines, like("DTSTART", p, false, loc, w.Start), like("DTEND", p, false, loc, w.End))
}

func (o object) addZone(loc *time.Location, at time.Time) {
	if slices.ContainsFunc(o.root.parts("VTIMEZONE"), func(z *comp) bool { id, _ := z.prop("TZID"); return id.value == loc.String() }) {
		return
	}
	o.root.kids = slices.Insert(o.root.kids, 0, zoneComp(loc, at))
}

// apply changes one event of the object.
func (o object) apply(c *comp, ch Change) {
	text := func(name string, v *string, also ...string) {
		if v == nil {
			return
		}
		c.drop(append(also, name)...)
		if s := clean(*v); s != "" {
			c.lines = append(c.lines, name+":"+escape.Replace(s))
		}
	}
	text("SUMMARY", ch.Title)
	text("LOCATION", ch.Location, "X-APPLE-STRUCTURED-LOCATION", "GEO")
	text("DESCRIPTION", ch.Notes, "X-ALT-DESC")
	if ch.URL != nil {
		c.drop("URL")
		if v := strings.Join(strings.Fields(clean(*ch.URL)), ""); v != "" {
			c.lines = append(c.lines, "URL:"+v)
		}
	}
	if ch.Alarms != nil {
		c.kids = slices.DeleteFunc(c.kids, func(k *comp) bool { return k.name == "VALARM" })
		c.drop("X-MOZ-LASTACK", "X-APPLE-DEFAULT-ALARM")
		for _, m := range *ch.Alarms {
			c.kids = append(c.kids, &comp{name: "VALARM", lines: []string{"ACTION:DISPLAY", "DESCRIPTION:Reminder", fmt.Sprintf("TRIGGER:-PT%dM", max(m, 0))}})
		}
	}
	if ch.When != nil {
		o.place(c, *ch.When)
	}
	if ch.Rule != nil {
		c.drop("RRULE", "RDATE", "EXDATE")
		_, day, _, _ := o.time(c, "DTSTART")
		c.lines = append(c.lines, "RRULE:"+ch.Rule.text(day))
	}
	o.touch(c)
}

// touch says that an event changed: other programs keep the version with the
// highest number.
func (o object) touch(c *comp) {
	n := 0
	if p, ok := c.prop("SEQUENCE"); ok {
		n, _ = strconv.Atoi(p.value)
	}
	stamp := o.now.UTC().Format("20060102T150405Z")
	c.set("SEQUENCE:" + strconv.Itoa(n+1))
	c.set("DTSTAMP:" + stamp)
	c.set("LAST-MODIFIED:" + stamp)
}

// NewUID makes the name of a new event.
func NewUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return fmt.Sprintf("%X-%X-%X-%X-%X", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// Create writes a new event.
func Create(uid string, ch Change, now time.Time) string {
	e := &comp{name: "VEVENT", lines: []string{"UID:" + uid, "CREATED:" + now.UTC().Format("20060102T150405Z")}}
	o := newObject(&comp{name: "VCALENDAR", lines: []string{"VERSION:2.0", "PRODID:-//Acorn//Acorn//EN", "CALSCALE:GREGORIAN"}, kids: []*comp{e}}, time.UTC, now)
	o.apply(e, ch)
	e.set("SEQUENCE:0")
	return o.root.String()
}

func open(data string, loc *time.Location, now time.Time) (object, error) {
	calendars, sound := parseTree(data)
	if !sound || len(calendars) != 1 {
		return object{}, ErrNotCalendar
	}
	return newObject(calendars[0], loc, now), nil
}

func (o object) repeats(master *comp) bool {
	if master == nil {
		return false
	}
	_, rule := master.prop("RRULE")
	_, dates := master.prop("RDATE")
	return rule || dates
}

// Update changes an event, or for a repeating one the date with this
// instance (future: and all after it). When the rest gets other times or
// words than the dates before, the series is cut in two: next is a new object
// for the later part, with the UID newUID. next is "" when there is none.
func Update(data, instance string, future bool, ch Change, newUID string, loc *time.Location, now time.Time) (same, next string, err error) {
	o, err := open(data, loc, now)
	if err != nil {
		return "", "", err
	}
	master, changed := o.find(instance)
	if !o.repeats(master) {
		e := master
		if changed != nil { // an invitation to one date of a series
			e = changed
		}
		if e == nil || instance != "" && changed == nil {
			return "", "", ErrNoDate
		}
		o.apply(e, ch)
		return o.root.String(), "", nil
	}
	first, day, p, ok := o.time(master, "DTSTART")
	at, _, okAt := parseTime(instance, o.zone(p))
	if !ok || !okAt {
		return "", "", ErrNoDate
	}
	if !future {
		ch.Rule = nil
		if changed == nil {
			if !o.has(master, at) {
				return "", "", ErrNoDate
			}
			changed = master.clone()
			changed.drop("RRULE", "RDATE", "EXDATE", "RECURRENCE-ID", "DTSTART", "DTEND", "DURATION")
			changed.lines = append(changed.lines, like("RECURRENCE-ID", p, day, o.zone(p), at), like("DTSTART", p, day, o.zone(p), at), like("DTEND", p, day, o.zone(p), after(at, o.length(master), day)))
			o.root.kids = append(o.root.kids, changed)
		}
		o.apply(changed, ch)
		o.touch(master)
		return o.root.String(), "", nil
	}
	if !at.After(first) { // all of it
		if changed != nil && ch.When != nil {
			o.remove(changed) // the new time is also for this date
		}
		o.whole(master, ch)
		return o.root.String(), "", nil
	}
	if changed == nil && !o.has(master, at) {
		return "", "", ErrNoDate
	}
	// The later part begins at the date, with the words and the rule of the
	// series.
	late := newObject(o.root.clone(), loc, now)
	base, moved := late.find(instance)
	if moved != nil && ch.When != nil {
		late.remove(moved)
	}
	base.drop("DTSTART", "DTEND", "DURATION", "RRULE", "EXDATE", "RDATE")
	base.lines = append(base.lines, like("DTSTART", p, day, o.zone(p), at), like("DTEND", p, day, o.zone(p), after(at, o.length(master), day)))
	for _, l := range master.lines {
		switch nameOf(l) {
		case "RRULE":
			base.lines = append(base.lines, "RRULE:"+fewer(l, len(repeat(first, valueOf(l), first, at))))
		case "EXDATE", "RDATE":
			if l := o.only(l, func(t time.Time) bool { return !t.Before(at) }); l != "" {
				base.lines = append(base.lines, l)
			}
		}
	}
	for _, e := range late.events() {
		if e == base {
			continue
		}
		if t, _, _, ok := late.time(e, "RECURRENCE-ID"); !ok || t.Before(at) {
			late.remove(e)
		}
	}
	late.whole(base, ch)
	for _, e := range late.events() {
		e.set("UID:" + newUID)
	}
	base.set("SEQUENCE:0")
	o.cut(master, at, day)
	return o.root.String(), late.root.String(), nil
}

// after adds a length; days are days, also when the clocks change.
func after(t time.Time, d time.Duration, day bool) time.Time {
	if day {
		return t.AddDate(0, 0, int((d+12*time.Hour)/(24*time.Hour)))
	}
	return t.Add(d)
}

// whole changes a series from its first date on. Dates that were left out or
// changed move with it; with another rule, or when times become days, they
// mean nothing any more.
func (o object) whole(master *comp, ch Change) {
	first, wasDay, _, _ := o.time(master, "DTSTART")
	day := wasDay
	if ch.When != nil {
		day = ch.When.AllDay
	}
	if ch.Rule != nil || day != wasDay {
		for _, e := range o.events() {
			if e != master {
				o.remove(e)
			}
		}
		master.drop("EXDATE", "RDATE")
	}
	old := slices.Clone(master.lines)
	o.apply(master, ch)
	if ch.When != nil {
		start, _, _, _ := o.time(master, "DTSTART")
		m := shift{first: first, start: start}
		if ch.Rule == nil {
			m.rule(master, day)
		}
		o.moveDates(master, old, m)
	}
	// What the user changes for all is also changed on the dates that differ,
	// but not their time: it was moved on purpose.
	ch.When = nil
	for _, e := range o.events() {
		if e != master {
			o.apply(e, ch)
		}
	}
}

// moveDates moves the dates that a series names beside its rule. old are its
// lines from before.
func (o object) moveDates(master *comp, old []string, m shift) {
	_, day, p, _ := o.time(master, "DTSTART")
	loc := o.zone(p)
	master.drop("EXDATE", "RDATE")
	for _, l := range old {
		q, _ := parseLine(l)
		if q.name != "EXDATE" && q.name != "RDATE" {
			continue
		}
		for _, t := range times(q.value, func(v string) (time.Time, bool, bool) { return parseTime(v, o.zone(q)) }) {
			master.lines = append(master.lines, like(q.name, p, day, loc, m.move(t)))
		}
	}
	for _, e := range o.events() {
		if t, _, _, ok := o.time(e, "RECURRENCE-ID"); ok {
			e.set(like("RECURRENCE-ID", p, day, loc, m.move(t)))
		}
	}
}

// shift is a move of a series: its first date was first and is start now,
// each in the zone in which the series counts its days.
type shift struct{ first, start time.Time }

// days is how many days later the series is. It goes by days and the clock,
// so that the change of the clocks does no harm.
func (m shift) days() int {
	midnight := func(t time.Time) time.Time {
		y, mo, d := t.Date()
		return time.Date(y, mo, d, 0, 0, 0, 0, time.UTC)
	}
	return int(midnight(m.start).Sub(midnight(m.first)) / (24 * time.Hour))
}

// move gives a date of the series its new day and time.
func (m shift) move(t time.Time) time.Time {
	y, mo, d := t.In(m.first.Location()).Date()
	h, mi, s := m.start.Clock()
	return time.Date(y, mo, d+m.days(), h, mi, s, 0, m.start.Location())
}

// rule moves the days that a rule names, and its end, along with the first
// date. wholeDays is the kind of the start now.
func (m shift) rule(c *comp, wholeDays bool) {
	p, ok := c.prop("RRULE")
	if !ok {
		return
	}
	parts := strings.Split(p.value, ";")
	for i, x := range parts {
		k, v, _ := strings.Cut(x, "=")
		k, v = strings.ToUpper(k), strings.ToUpper(strings.TrimSpace(v))
		one := !strings.Contains(v, ",")
		switch {
		case k == "UNTIL":
			v = m.end(v, wholeDays)
		case m.days() == 0:
			continue
		case k == "BYMONTHDAY" && one:
			v = strconv.Itoa(m.start.Day())
		case k == "BYMONTH" && one:
			v = strconv.Itoa(int(m.start.Month()))
		case k == "BYDAY":
			v = m.weekdays(v)
		default:
			continue
		}
		parts[i] = k + "=" + v
	}
	c.set("RRULE:" + strings.Join(parts, ";"))
}

// end moves the UNTIL of a rule: to the new time on the day of the last date
// it allows, so that no date is lost or added.
func (m shift) end(until string, wholeDays bool) string {
	t, day, ok := parseTime(until, m.first.Location())
	if !ok {
		return until
	}
	t = t.In(m.first.Location())
	y, mo, d := t.Date()
	h, mi, s := m.first.Clock()
	if !day && time.Date(y, mo, d, h, mi, s, 0, t.Location()).After(t) {
		t = t.AddDate(0, 0, -1) // it ends before the date of that day
	}
	if t = m.move(t); wholeDays {
		return t.Format("20060102")
	}
	return t.UTC().Format("20060102T150405Z")
}

// weekdays moves the days of BYDAY.
func (m shift) weekdays(v string) string {
	if !strings.Contains(v, ",") && len(v) > 2 && slices.Contains(dayNames, v[len(v)-2:]) { // the second Tuesday
		n := (m.start.Day()-1)/7 + 1
		if v[0] == '-' {
			last := time.Date(m.start.Year(), m.start.Month()+1, 0, 0, 0, 0, 0, time.UTC).Day()
			n = -((last-m.start.Day())/7 + 1)
		}
		return strconv.Itoa(n) + dayNames[m.start.Weekday()]
	}
	var out []string
	for _, d := range strings.Split(v, ",") {
		if n := slices.Index(dayNames, strings.TrimSpace(d)); n >= 0 {
			out = append(out, dayNames[((n+m.days())%7+7)%7])
		}
	}
	if len(out) == 0 {
		return v
	}
	return strings.Join(out, ",")
}

// fewer takes the dates that are gone off the COUNT of a rule.
func fewer(line string, gone int) string {
	parts := strings.Split(valueOf(line), ";")
	for i, x := range parts {
		if k, v, _ := strings.Cut(x, "="); strings.EqualFold(k, "COUNT") {
			if n, err := strconv.Atoi(v); err == nil {
				parts[i] = "COUNT=" + strconv.Itoa(max(n-gone, 1))
			}
		}
	}
	return strings.Join(parts, ";")
}

// only keeps those times of an EXDATE or RDATE line that fit.
func (o object) only(line string, fits func(time.Time) bool) string {
	p, _ := parseLine(line)
	var keep []string
	for _, v := range strings.Split(p.value, ",") {
		x, _, _ := strings.Cut(v, "/")
		if t, _, ok := parseTime(x, o.zone(p)); ok && fits(t) {
			keep = append(keep, v)
		}
	}
	if len(keep) == 0 {
		return ""
	}
	return strings.TrimSuffix(line, p.value) + strings.Join(keep, ",")
}

// has reports whether the rule of a series has a date.
func (o object) has(master *comp, at time.Time) bool {
	first, _, _, _ := o.time(master, "DTSTART")
	gone, there := false, false
	for _, l := range master.lines {
		switch nameOf(l) {
		case "RRULE":
			there = there || slices.ContainsFunc(repeat(first, valueOf(l), at, at.Add(time.Second)), at.Equal)
		case "RDATE":
			there = there || o.only(l, at.Equal) != ""
		case "EXDATE":
			gone = gone || o.only(l, at.Equal) != ""
		}
	}
	return (there || first.Equal(at)) && !gone
}

// cut ends a series before a date.
func (o object) cut(master *comp, at time.Time, day bool) {
	for _, l := range slices.Clone(master.lines) {
		p, _ := parseLine(l)
		switch p.name {
		case "RRULE":
			parts := slices.DeleteFunc(strings.Split(p.value, ";"), func(x string) bool {
				k, _, _ := strings.Cut(x, "=")
				return strings.EqualFold(k, "COUNT") || strings.EqualFold(k, "UNTIL")
			})
			until := at.Add(-time.Second).UTC().Format("20060102T150405Z")
			if day {
				until = at.AddDate(0, 0, -1).Format("20060102")
			}
			master.set("RRULE:" + strings.Join(append(parts, "UNTIL="+until), ";"))
		case "EXDATE", "RDATE":
			i := slices.Index(master.lines, l)
			if keep := o.only(l, func(t time.Time) bool { return t.Before(at) }); keep != "" {
				master.lines[i] = keep
			} else {
				master.lines = slices.Delete(master.lines, i, i+1)
			}
		}
	}
	for _, e := range o.events() {
		if t, _, _, ok := o.time(e, "RECURRENCE-ID"); ok && !t.Before(at) {
			o.remove(e)
		}
	}
	o.touch(master)
}

// Delete takes a date (future: and all after it) out of an event. "" means
// that nothing is left and the object can go.
func Delete(data, instance string, future bool, loc *time.Location, now time.Time) (string, error) {
	o, err := open(data, loc, now)
	if err != nil {
		return "", err
	}
	master, changed := o.find(instance)
	if !o.repeats(master) {
		if instance != "" && changed == nil {
			return "", ErrNoDate
		}
		if instance == "" || len(o.events()) == 1 {
			return "", nil
		}
		o.remove(changed)
		return o.root.String(), nil
	}
	first, day, p, ok := o.time(master, "DTSTART")
	at, _, okAt := parseTime(instance, o.zone(p))
	if !ok || !okAt || changed == nil && !o.has(master, at) {
		return "", ErrNoDate
	}
	if future {
		if !at.After(first) {
			return "", nil
		}
		o.cut(master, at, day)
		return o.root.String(), nil
	}
	if changed != nil {
		o.remove(changed)
	}
	master.lines = append(master.lines, like("EXDATE", p, day, o.zone(p), at))
	o.touch(master)
	return o.root.String(), nil
}

// zoneComp writes the rules of a time zone, as they are around a time.
func zoneComp(loc *time.Location, at time.Time) *comp {
	c := &comp{name: "VTIMEZONE", lines: []string{"TZID:" + loc.String()}}
	offset := func(s int) string {
		sign := "+"
		if s < 0 {
			sign, s = "-", -s
		}
		return fmt.Sprintf("%s%02d%02d", sign, s/3600, s%3600/60)
	}
	part := func(t time.Time, from int, rule string) *comp {
		name, to := t.Zone()
		k := &comp{name: "STANDARD", lines: []string{"DTSTART:" + t.UTC().Add(time.Duration(from)*time.Second).Format("20060102T150405"),
			"TZOFFSETFROM:" + offset(from), "TZOFFSETTO:" + offset(to), "TZNAME:" + name}}
		if t.IsDST() {
			k.name = "DAYLIGHT"
		}
		if rule != "" {
			k.lines = append(k.lines, "RRULE:"+rule)
		}
		return k
	}
	at = at.In(loc)
	begin, end := at.ZoneBounds()
	if begin.IsZero() || end.IsZero() { // no changes any more
		_, off := at.Zone()
		start := time.Date(1970, 1, 1, 0, 0, 0, 0, loc)
		if !begin.IsZero() {
			start = begin
			_, off = begin.Add(-time.Second).Zone()
		}
		c.kids = append(c.kids, part(start.In(loc), off, ""))
		c.kids[0].name = "STANDARD"
		return c
	}
	for _, t := range []time.Time{begin.In(loc), end.In(loc)} {
		_, from := t.Add(-time.Second).Zone()
		wall := t.UTC().Add(time.Duration(from) * time.Second) // the clock before the change
		days := time.Date(wall.Year(), wall.Month()+1, 0, 0, 0, 0, 0, time.UTC).Day()
		n := (wall.Day()-1)/7 + 1
		if wall.Day()+7 > days {
			n = -1
		}
		c.kids = append(c.kids, part(t, from, fmt.Sprintf("FREQ=YEARLY;BYMONTH=%d;BYDAY=%d%s", wall.Month(), n, dayNames[wall.Weekday()])))
	}
	return c
}

// RuleText says in words how something repeats, with the last day as it is in
// loc.
func RuleText(rule string, loc *time.Location) string {
	v := map[string]string{}
	for _, x := range strings.Split(rule, ";") {
		k, w, _ := strings.Cut(x, "=")
		v[strings.ToUpper(k)] = strings.ToUpper(w)
	}
	unit := map[string]string{"DAILY": "day", "WEEKLY": "week", "MONTHLY": "month", "YEARLY": "year"}[v["FREQ"]]
	if unit == "" {
		return "in a way of its own"
	}
	s := "every " + unit
	if n, _ := strconv.Atoi(v["INTERVAL"]); n > 1 {
		s = fmt.Sprintf("every %d %ss", n, unit)
	}
	if v["BYDAY"] != "" {
		s += " on " + strings.ReplaceAll(strings.ToLower(longDays.Replace(v["BYDAY"])), ",", ", ")
	}
	if t, _, ok := parseTime(v["UNTIL"], loc); ok {
		s += " until " + t.In(loc).Format(time.DateOnly)
	}
	if v["COUNT"] != "" {
		s += ", " + v["COUNT"] + " times"
	}
	return s
}

var longDays = strings.NewReplacer("SU", "sun", "MO", "mon", "TU", "tue", "WE", "wed", "TH", "thu", "FR", "fri", "SA", "sat")
