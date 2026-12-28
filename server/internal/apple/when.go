package apple

import (
	"encoding/json"
	"strings"
	"time"
)

const (
	localLayout = "2006-01-02T15:04"
	dayText     = "Mon 2 Jan 2006"
	timeText    = "Mon 2 Jan 2006, 15:04"
)

type Day string

func DayOf(t time.Time) Day { return Day(t.Format(time.DateOnly)) }

func (d *Day) UnmarshalJSON(raw []byte) error {
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return err
	}
	if s != "" {
		if _, err := time.Parse(time.DateOnly, s); err != nil {
			return err
		}
	}
	*d = Day(s)
	return nil
}

func (d Day) Start(loc *time.Location) time.Time {
	t, _ := time.Parse(time.DateOnly, string(d))
	return startOfDay(t, 0, loc)
}

func (d Day) forPeople() string { return d.Start(time.UTC).Format(dayText) }

// startOfDay is the first moment of the day that t shows, some days later, in
// a time zone. That is not always 00:00: where the clock jumps over midnight,
// time.Date can answer with the evening before.
func startOfDay(t time.Time, later int, loc *time.Location) time.Time {
	y, m, d := t.Date()
	at := time.Date(y, m, d+later, 0, 0, 0, 0, loc)
	if at.Day() != time.Date(y, m, d+later, 12, 0, 0, 0, loc).Day() {
		at = at.Add(time.Hour)
	}
	return at
}

type moment struct {
	at      time.Time
	dayOnly bool
}

func parseMoment(name, v string, loc *time.Location) (moment, error) {
	v = strings.TrimSpace(v)
	if t, err := time.Parse(time.DateOnly, v); err == nil {
		return moment{startOfDay(t, 0, loc), true}, nil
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

type span struct {
	from, to          time.Time
	firstDay, lastDay Day
}

func (s span) params(loc *time.Location) map[string]any {
	return map[string]any{"from": s.from.UTC().Format(time.RFC3339), "to": s.to.UTC().Format(time.RFC3339),
		"fromDay": s.firstDay, "toDay": s.lastDay, "timeZone": loc.String()}
}

func (s span) query(loc *time.Location) EventQuery {
	return EventQuery{From: s.from.UTC().Truncate(time.Second), To: s.to.UTC().Truncate(time.Second), FromDay: s.firstDay, ToDay: s.lastDay, TimeZone: loc.String()}
}

func parseSpan(from, to string, now time.Time, loc *time.Location, days, maxDays int, startToday bool) (span, error) {
	now = now.In(loc)
	start := now
	if startToday {
		start = startOfDay(now, 0, loc)
	}
	if from != "" {
		m, err := parseMoment("from", from, loc)
		if err != nil {
			return span{}, err
		}
		start = m.at
	}
	end := startOfDay(start, days, loc)
	if to != "" {
		m, err := parseMoment("to", to, loc)
		if err != nil {
			return span{}, err
		}
		end = m.at
		if m.dayOnly {
			end = startOfDay(end, 1, loc)
		}
	}
	if !end.After(start) {
		return span{}, errorf("The range is empty: \"to\" (%s) must be after \"from\" (%s).", end.Format(localLayout), start.Format(localLayout))
	}
	if end.After(start.AddDate(0, 0, maxDays+1)) {
		return span{}, errorf("The range is too long. Ask for at most %d days at a time.", maxDays)
	}
	return span{start, end, DayOf(start), DayOf(end.Add(-time.Nanosecond))}, nil
}

func local(t time.Time, loc *time.Location) string {
	if t.IsZero() {
		return ""
	}
	return t.In(loc).Format(localLayout)
}

func weekday(v string) string {
	if len(v) < 10 {
		return ""
	}
	t, err := time.Parse(time.DateOnly, v[:10])
	if err != nil {
		return ""
	}
	return t.Format("Mon")
}
