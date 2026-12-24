package apple

import (
	"fmt"
	"strings"
	"time"
)

const (
	dayLayout   = "2006-01-02"
	localLayout = "2006-01-02T15:04"
)

// moment is a time a model gave: a day, or a point in time.
type moment struct {
	at      time.Time // start of the day in the user's zone when dayOnly
	dayOnly bool
}

// parseMoment reads "2026-03-05", "2026-03-05T14:00" (the user's zone) or a
// time with an offset or Z.
func parseMoment(name, v string, loc *time.Location) (moment, error) {
	v = strings.TrimSpace(v)
	if t, err := time.ParseInLocation(dayLayout, v, loc); err == nil {
		return moment{t, true}, nil
	}
	v = strings.Replace(v, " ", "T", 1)
	for _, l := range []string{time.RFC3339Nano, "2006-01-02T15:04Z07:00"} {
		if t, err := time.Parse(l, v); err == nil {
			return moment{t.In(loc), false}, nil
		}
	}
	for _, l := range []string{localLayout, "2006-01-02T15:04:05"} {
		t, err := time.ParseInLocation(l, v, loc)
		if err != nil {
			continue
		}
		if t.Format(l) != v {
			return moment{}, errorf("%s: %s does not exist in %s, because the clocks change there. Choose another time.", name, v, loc)
		}
		return moment{t, false}, nil
	}
	return moment{}, errorf("%s: %q is not a time. Write a day as 2026-03-05 or a time as 2026-03-05T14:00 (the user's time zone).", name, v)
}

// span is a range of time: from is part of it, to is not. The days name the
// same range for all-day events, which have no time zone (lastDay is part of it).
type span struct {
	from, to          time.Time
	firstDay, lastDay string
}

func (s span) params(loc *time.Location) map[string]any {
	return map[string]any{"from": s.from.UTC().Format(time.RFC3339), "to": s.to.UTC().Format(time.RFC3339),
		"fromDay": s.firstDay, "toDay": s.lastDay, "timeZone": loc.String()}
}

// parseSpan reads a range. Without from it starts now or today (startToday);
// without to it is days long. A to that is only a day includes that day.
func parseSpan(from, to string, now time.Time, loc *time.Location, days, maxDays int, startToday bool) (span, error) {
	now = now.In(loc)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	var sp span
	start := now
	if startToday {
		start = today
	}
	if from != "" {
		m, err := parseMoment("from", from, loc)
		if err != nil {
			return sp, err
		}
		start = m.at
	}
	end := time.Date(start.Year(), start.Month(), start.Day()+days, 0, 0, 0, 0, loc)
	if to != "" {
		m, err := parseMoment("to", to, loc)
		if err != nil {
			return sp, err
		}
		end = m.at
		if m.dayOnly {
			end = end.AddDate(0, 0, 1)
		}
	}
	if !end.After(start) {
		return sp, errorf("The range is empty: \"to\" (%s) must be after \"from\" (%s).", end.Format(localLayout), start.Format(localLayout))
	}
	if end.After(start.AddDate(0, 0, maxDays+1)) {
		return sp, errorf("The range is too long. Ask for at most %d days at a time.", maxDays)
	}
	sp.from, sp.to = start, end
	sp.firstDay = start.Format(dayLayout)
	sp.lastDay = end.Add(-time.Nanosecond).In(loc).Format(dayLayout)
	return sp, nil
}

// local writes a time in the user's zone: "2026-03-05T14:00".
func local(t time.Time, loc *time.Location) string {
	if t.IsZero() {
		return ""
	}
	return t.In(loc).Format(localLayout)
}

// weekday of a day or time that starts with 2006-01-02.
func weekday(v string) string {
	if len(v) < 10 {
		return ""
	}
	t, err := time.Parse(dayLayout, v[:10])
	if err != nil {
		return ""
	}
	return t.Format("Mon")
}

// forPeople writes a range for an approval card.
func forPeople(start, end time.Time, allDay bool, firstDay, lastDay string, loc *time.Location) string {
	if allDay {
		a, _ := time.Parse(dayLayout, firstDay)
		b, _ := time.Parse(dayLayout, lastDay)
		if firstDay == lastDay || lastDay == "" {
			return a.Format("Mon 2 Jan 2006") + ", all day"
		}
		return a.Format("Mon 2 Jan 2006") + " to " + b.Format("Mon 2 Jan 2006") + ", all day"
	}
	a, b := start.In(loc), end.In(loc)
	zone := loc.String()
	if a.Format(dayLayout) == b.Format(dayLayout) {
		return fmt.Sprintf("%s to %s (%s)", a.Format("Mon 2 Jan 2006, 15:04"), b.Format("15:04"), zone)
	}
	return fmt.Sprintf("%s to %s (%s)", a.Format("Mon 2 Jan 2006, 15:04"), b.Format("Mon 2 Jan 2006, 15:04"), zone)
}
