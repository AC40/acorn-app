package ics

import (
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// This part reads a calendar as a tree of its parts and lines, for the list of
// dates and for a change. Both must understand the zones and the times in the
// same way: a change finds its date by the name that the list gave it.

type comp struct {
	name  string
	lines []string
	kids  []*comp
}

// maxDepth is more than any calendar has: an alert lies three deep. Without a
// limit, a text of a stranger could make the reading take for ever.
const maxDepth = 10

// parseTree returns the calendars (VCALENDAR) in a text. sound is false when a
// part has no end, or an end has no part: what is there can be read, but not
// written back.
func parseTree(data string) (calendars []*comp, sound bool) {
	root := &comp{}
	stack := []*comp{root}
	sound = true
	// shut closes the innermost part. One that was not at its end is left out,
	// but not the parts in it.
	shut := func(ended bool) {
		c := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		up := stack[len(stack)-1]
		if ended || c.name == "VCALENDAR" {
			up.kids = append(up.kids, c)
		} else {
			up.kids = append(up.kids, c.kids...)
		}
		sound = sound && ended
	}
	for _, l := range unfold(strings.TrimPrefix(data, "\ufeff")) {
		if strings.TrimSpace(l) == "" {
			continue
		}
		switch nameOf(l) {
		case "BEGIN":
			if len(stack) > maxDepth {
				return nil, false
			}
			stack = append(stack, &comp{name: strings.ToUpper(strings.TrimSpace(valueOf(l)))})
		case "END":
			name := strings.ToUpper(strings.TrimSpace(valueOf(l)))
			if !slices.ContainsFunc(stack[1:], func(c *comp) bool { return c.name == name }) {
				sound = false
				continue
			}
			for stack[len(stack)-1].name != name {
				shut(false)
			}
			shut(true)
		default:
			top := stack[len(stack)-1]
			top.lines = append(top.lines, l)
		}
	}
	for len(stack) > 1 {
		shut(false)
	}
	return root.parts("VCALENDAR"), sound
}

// parts returns the parts of a kind that lie right inside.
func (c *comp) parts(name string) (out []*comp) {
	for _, k := range c.kids {
		if k.name == name {
			out = append(out, k)
		}
	}
	return out
}

func (c *comp) write(b *strings.Builder) {
	b.WriteString("BEGIN:" + c.name + "\r\n")
	for _, l := range c.lines {
		fold(b, l)
	}
	for _, k := range c.kids {
		k.write(b)
	}
	b.WriteString("END:" + c.name + "\r\n")
}

func (c *comp) String() string {
	var b strings.Builder
	c.write(&b)
	return b.String()
}

// fold breaks a line at 75 bytes, never inside a letter.
func fold(b *strings.Builder, l string) {
	room := 75
	for len(l) > room {
		n := room
		for n > 1 && !utf8.RuneStart(l[n]) {
			n--
		}
		b.WriteString(l[:n] + "\r\n ")
		l, room = l[n:], 74
	}
	b.WriteString(l + "\r\n")
}

func (c *comp) clone() *comp {
	n := &comp{name: c.name, lines: slices.Clone(c.lines)}
	for _, k := range c.kids {
		n.kids = append(n.kids, k.clone())
	}
	return n
}

// nameOf is the name of a line, in capitals.
func nameOf(line string) string {
	i := strings.IndexAny(line, ":;")
	if i < 0 {
		return ""
	}
	return strings.ToUpper(strings.TrimSpace(line[:i]))
}

func valueOf(line string) string {
	p, _ := parseLine(line)
	return p.value
}

func (c *comp) prop(name string) (prop, bool) {
	for _, l := range c.lines {
		if nameOf(l) != name {
			continue
		}
		if p, ok := parseLine(l); ok {
			return p, true
		}
	}
	return prop{}, false
}

func (c *comp) drop(names ...string) {
	c.lines = slices.DeleteFunc(c.lines, func(l string) bool { return slices.Contains(names, nameOf(l)) })
}

// set puts a line in the place of those with its name.
func (c *comp) set(line string) {
	name := nameOf(line)
	i := slices.IndexFunc(c.lines, func(l string) bool { return nameOf(l) == name })
	c.drop(name)
	if i < 0 || i > len(c.lines) {
		i = len(c.lines)
	}
	c.lines = slices.Insert(c.lines, i, line)
}

// object is a calendar with its times understood.
type object struct {
	root  *comp
	loc   *time.Location // of times without a zone
	now   time.Time
	rules map[string]*comp          // the zones that the calendar describes
	zones map[string]*time.Location // those that were looked up
}

// newObject reads the zones of a calendar. loc is the zone of the user; it
// counts for times without one, unless the calendar names its own.
func newObject(root *comp, loc *time.Location, now time.Time) object {
	o := object{root: root, loc: loc, now: now, rules: map[string]*comp{}, zones: map[string]*time.Location{}}
	for _, z := range root.parts("VTIMEZONE") {
		if id, ok := z.prop("TZID"); ok && o.rules[id.value] == nil {
			o.rules[id.value] = z
		}
	}
	if own, ok := root.prop("X-WR-TIMEZONE"); ok {
		o.loc = findZone(own.value, nil, loc)
	}
	return o
}

// zone is the zone of the times in a property.
func (o object) zone(p prop) *time.Location {
	id := p.params["TZID"]
	if id == "" {
		return o.loc
	}
	if o.zones[id] == nil {
		o.zones[id] = findZone(id, zoneOf(o.rules[id]), o.loc)
	}
	return o.zones[id]
}

// zoneOf reads the rules of a zone, nil when there are none.
func zoneOf(c *comp) *zoneRules {
	if c == nil {
		return nil
	}
	z := &zoneRules{}
	for _, part := range c.kids {
		var p zonePart
		for _, l := range part.lines {
			if x, ok := parseLine(l); ok {
				p.read(x)
			}
		}
		switch part.name {
		case "STANDARD":
			z.standard.replace(p)
		case "DAYLIGHT":
			z.daylight.replace(p)
		}
	}
	return z
}

func (o object) time(c *comp, name string) (t time.Time, day bool, p prop, ok bool) {
	if p, ok = c.prop(name); !ok {
		return t, false, p, false
	}
	t, day, ok = parseTime(p.value, o.zone(p))
	return t, day, p, ok
}

func (o object) events() []*comp { return o.root.parts("VEVENT") }

// find returns the event with the rule, and the changed date for instance.
func (o object) find(instance string) (master, changed *comp) {
	for _, e := range o.events() {
		if t, day, _, ok := o.time(e, "RECURRENCE-ID"); !ok {
			master = e
		} else if instance != "" && instanceKey(t, day) == instance {
			changed = e
		}
	}
	return master, changed
}

func (o object) remove(c *comp) {
	o.root.kids = slices.DeleteFunc(o.root.kids, func(k *comp) bool { return k == c })
}

func (o object) length(c *comp) time.Duration {
	st, day, _, _ := o.time(c, "DTSTART")
	if en, _, _, ok := o.time(c, "DTEND"); ok {
		return en.Sub(st)
	}
	if p, ok := c.prop("DURATION"); ok {
		if d, before, ok := parseDuration(p.value); ok && !before {
			return d
		}
	}
	if day {
		return 24 * time.Hour
	}
	return 0
}
