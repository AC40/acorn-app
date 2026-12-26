package ics

import (
	"encoding/binary"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// zoneRules are the rules that a calendar gives for a zone of its own.
type zoneRules struct{ standard, daylight zonePart }

// zonePart is a STANDARD or DAYLIGHT part.
type zonePart struct {
	offset, start, rule string
}

func (z *zonePart) read(p prop) {
	switch p.name {
	case "TZOFFSETTO":
		z.offset = strings.TrimSpace(p.value)
	case "DTSTART":
		z.start = strings.TrimSpace(p.value)
	case "RRULE":
		z.rule = strings.ToUpper(p.value)
	}
}

// replace takes another part of the same kind. Of several, one that goes on
// every year counts, else the last one: the others are from the past.
func (z *zonePart) replace(by zonePart) {
	_, on := by.change()
	_, was := z.change()
	if z.offset == "" || on && !was || on == was && by.start >= z.start {
		*z = by
	}
}

// seconds east of UTC.
func (z zonePart) seconds() (int, bool) {
	o := z.offset
	if len(o) < 5 || o[0] != '+' && o[0] != '-' {
		return 0, false
	}
	h, err1 := strconv.Atoi(o[1:3])
	m, err2 := strconv.Atoi(o[3:5])
	if err1 != nil || err2 != nil {
		return 0, false
	}
	s := h*3600 + m*60
	if o[0] == '-' {
		s = -s
	}
	return s, true
}

// change writes when this part begins each year, as in a TZ variable:
// "M10.5.0/3:00:00" is the last Sunday of October at 3.
func (z zonePart) change() (string, bool) {
	t, day, ok := parseTime(strings.TrimSuffix(z.start, "Z"), time.UTC)
	if !ok || day || z.rule == "" || strings.Contains(z.rule, "UNTIL=") {
		return "", false
	}
	month, week, weekday := int(t.Month()), 0, -1
	for _, p := range strings.Split(z.rule, ";") {
		k, v, _ := strings.Cut(p, "=")
		switch k {
		case "FREQ":
			if v != "YEARLY" {
				return "", false
			}
		case "BYMONTH":
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 || n > 12 {
				return "", false
			}
			month = n
		case "BYDAY":
			if len(v) < 2 {
				return "", false
			}
			d, ok := weekdays[v[len(v)-2:]]
			if !ok {
				return "", false
			}
			weekday = int(d)
			if n, err := strconv.Atoi(v[:len(v)-2]); err == nil {
				week = n
			}
		case "BYMONTHDAY": // "SU" and the days 8 to 14 are the second Sunday
			var days []int
			for _, x := range strings.Split(v, ",") {
				if n, err := strconv.Atoi(x); err == nil {
					days = append(days, n)
				}
			}
			if len(days) == 7 {
				if first := slices.Min(days); first%7 == 1 {
					week = first/7 + 1
				}
			}
		}
	}
	if week == -1 {
		week = 5
	}
	if week < 1 || week > 5 || weekday < 0 {
		return "", false
	}
	return fmt.Sprintf("M%d.%d.%d/%s", month, week, weekday, t.Format("15:04:05")), true
}

// location makes a zone of the rules, nil when they say nothing.
func (z *zoneRules) location(name string) *time.Location {
	if z == nil {
		return nil
	}
	std, ok := z.standard.seconds()
	if !ok {
		return nil
	}
	dst, ok := z.daylight.seconds()
	from, ok1 := z.daylight.change()
	to, ok2 := z.standard.change()
	if !ok || !ok1 || !ok2 {
		return time.FixedZone(name, std)
	}
	// A TZ variable counts west of UTC.
	west := func(s int) string {
		sign := ""
		if s = -s; s < 0 {
			sign, s = "-", -s
		}
		return fmt.Sprintf("%s%d:%02d", sign, s/3600, s/60%60)
	}
	l, err := time.LoadLocationFromTZData(name, zoneFile(std, "<STD>"+west(std)+"<DST>"+west(dst)+","+from+","+to))
	if err != nil {
		return time.FixedZone(name, std)
	}
	return l
}

// zoneFile is a time zone file (RFC 8536) with nothing in it but a rule.
func zoneFile(offset int, rule string) []byte {
	var b []byte
	for range 2 { // once for old readers, once for the others
		b = append(b, "TZif2"...)
		b = append(b, make([]byte, 15)...)
		for _, n := range []uint32{0, 0, 0, 0, 1, 4} { // one kind of time, a name of 4 bytes
			b = binary.BigEndian.AppendUint32(b, n)
		}
		b = binary.BigEndian.AppendUint32(b, uint32(int32(offset)))
		b = append(b, 0, 0)
		b = append(b, "STD\x00"...)
	}
	return append(b, "\n"+rule+"\n"...)
}
