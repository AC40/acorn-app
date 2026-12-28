package ics

import (
	"slices"
	"strconv"
	"strings"
	"time"
)

type weekdayRule struct {
	n   int
	day time.Weekday
}

var weekdays = map[string]time.Weekday{"SU": 0, "MO": 1, "TU": 2, "WE": 3, "TH": 4, "FR": 5, "SA": 6}

type rule struct {
	freq            string
	interval, count int
	last            time.Time
	byDay           []weekdayRule
	byMonthDay      []int
	byMonth         []int
	bySetPos        []int
	weekStart       time.Weekday
}

func parseRule(text string, loc *time.Location) rule {
	r := rule{interval: 1, weekStart: time.Monday}
	unknownDays := false
	for _, p := range strings.Split(text, ";") {
		k, v, _ := strings.Cut(p, "=")
		v = strings.ToUpper(strings.TrimSpace(v))
		switch strings.ToUpper(k) {
		case "FREQ":
			r.freq = v
		case "INTERVAL":
			if n, err := strconv.Atoi(v); err == nil && n > 0 {
				r.interval = n
			}
		case "COUNT":
			r.count, _ = strconv.Atoi(v)
		case "UNTIL":
			if t, day, ok := parseTime(v, loc); ok {
				if day {
					t = t.Add(24*time.Hour - time.Second)
				}
				r.last = t
			}
		case "BYDAY":
			for _, x := range strings.Split(v, ",") {
				if len(x) < 2 {
					continue
				}
				if d, ok := weekdays[x[len(x)-2:]]; ok {
					n, _ := strconv.Atoi(x[:len(x)-2])
					r.byDay = append(r.byDay, weekdayRule{n, d})
				}
			}
		case "BYMONTHDAY":
			r.byMonthDay = numbers(v)
		case "BYMONTH":
			r.byMonth = numbers(v)
			slices.Sort(r.byMonth)
		case "BYSETPOS":
			r.bySetPos = numbers(v)
		case "BYWEEKNO", "BYYEARDAY":
			unknownDays = true
		case "WKST":
			if d, ok := weekdays[v]; ok {
				r.weekStart = d
			}
		}
	}
	if unknownDays {
		r.byDay, r.byMonthDay = nil, nil
	}
	return r
}

func numbers(v string) (out []int) {
	for _, x := range strings.Split(v, ",") {
		if n, err := strconv.Atoi(strings.TrimSpace(x)); err == nil {
			out = append(out, n)
		}
	}
	return out
}

func repeat(start time.Time, text string, from, until time.Time) []time.Time {
	r := parseRule(text, start.Location())
	switch r.freq {
	case "DAILY", "WEEKLY", "MONTHLY", "YEARLY":
	default:
		return []time.Time{start}
	}
	var out []time.Time
	n := 0
	for step := range 40000 {
		begin, dates := r.period(start, step*r.interval)
		if begin.After(until) {
			break
		}
		for _, t := range r.picked(dates) {
			if t.Before(start) {
				continue
			}
			if !r.last.IsZero() && t.After(r.last) {
				return out
			}
			if n++; r.count > 0 && n > r.count {
				return out
			}
			if !t.Before(from) && t.Before(until) {
				out = append(out, t)
			}
		}
	}
	return out
}

func (r rule) period(start time.Time, k int) (begin time.Time, dates []time.Time) {
	y, m, d := start.Date()
	h, mi, s := start.Clock()
	at := func(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, h, mi, s, 0, start.Location()) }
	month := func(y int, m time.Month) {
		days := time.Date(y, m+1, 0, 0, 0, 0, 0, time.UTC).Day()
		for x := 1; x <= days; x++ {
			if t := at(y, m, x); r.names(t.Weekday(), x, days) && r.monthDay(x, days, d) {
				dates = append(dates, t)
			}
		}
	}
	switch r.freq {
	case "DAILY":
		begin = at(y, m, d+k)
		if r.inMonth(begin.Month()) && r.weekday(begin.Weekday()) && (len(r.byMonthDay) == 0 || slices.Contains(r.byMonthDay, begin.Day())) {
			dates = []time.Time{begin}
		}
	case "WEEKLY":
		first := d - (int(start.Weekday())-int(r.weekStart)+7)%7 + 7*k
		begin = at(y, m, first)
		for i := range 7 {
			t := at(y, m, first+i)
			if r.inMonth(t.Month()) && r.weekday(t.Weekday()) && (len(r.byDay) > 0 || t.Weekday() == start.Weekday()) {
				dates = append(dates, t)
			}
		}
	case "MONTHLY":
		begin = time.Date(y, m+time.Month(k), 1, 0, 0, 0, 0, start.Location())
		if r.inMonth(begin.Month()) {
			month(begin.Year(), begin.Month())
		}
	case "YEARLY":
		y += k
		begin = time.Date(y, 1, 1, 0, 0, 0, 0, start.Location())
		switch {
		case len(r.byMonth) > 0:
			for _, m := range r.byMonth {
				month(y, time.Month(m))
			}
		case len(r.byMonthDay) > 0:
			for m := time.January; m <= time.December; m++ {
				month(y, m)
			}
		case len(r.byDay) > 0:
			days := time.Date(y, 12, 31, 0, 0, 0, 0, time.UTC).YearDay()
			for x := 1; x <= days; x++ {
				if t := at(y, 1, x); r.names(t.Weekday(), x, days) {
					dates = append(dates, t)
				}
			}
		default:
			month(y, m)
		}
	}
	return begin, dates
}

func (r rule) inMonth(m time.Month) bool {
	return len(r.byMonth) == 0 || slices.Contains(r.byMonth, int(m))
}

func (r rule) weekday(d time.Weekday) bool {
	return len(r.byDay) == 0 || slices.ContainsFunc(r.byDay, func(w weekdayRule) bool { return w.day == d })
}

func (r rule) names(d time.Weekday, x, days int) bool {
	return len(r.byDay) == 0 || slices.ContainsFunc(r.byDay, func(w weekdayRule) bool {
		return w.day == d && (w.n == 0 || w.n == (x-1)/7+1 || -w.n == (days-x)/7+1)
	})
}

func (r rule) monthDay(x, days, first int) bool {
	if len(r.byMonthDay) == 0 {
		return len(r.byDay) > 0 || x == first
	}
	return slices.Contains(r.byMonthDay, x) || slices.Contains(r.byMonthDay, x-days-1)
}

func (r rule) picked(dates []time.Time) []time.Time {
	if len(r.bySetPos) == 0 {
		return dates
	}
	var out []time.Time
	for i, t := range dates {
		if slices.Contains(r.bySetPos, i+1) || slices.Contains(r.bySetPos, i-len(dates)) {
			out = append(out, t)
		}
	}
	return out
}
