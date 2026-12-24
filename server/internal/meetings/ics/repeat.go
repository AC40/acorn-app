package ics

import (
	"slices"
	"strconv"
	"strings"
	"time"
)

type weekdayRule struct {
	n   int // 0 = every, 1 = first, -1 = last
	day time.Weekday
}

var weekdays = map[string]time.Weekday{"SU": 0, "MO": 1, "TU": 2, "WE": 3, "TH": 4, "FR": 5, "SA": 6}

// repeat writes a rule out: all starts in [from, until). The clock time stays
// the same when the clocks change. Parts of a rule that calendars of people
// do not use (BYHOUR, BYYEARDAY, BYWEEKNO, SECONDLY to HOURLY) are not read.
func repeat(start time.Time, rule string, from, until time.Time) []time.Time {
	if rule == "" {
		return []time.Time{start}
	}
	freq, interval, count := "", 1, 0
	var last time.Time
	var byDay []weekdayRule
	var byMonthDay, byMonth, bySetPos []int
	wkst := time.Monday
	ints := func(v string) (out []int) {
		for _, x := range strings.Split(v, ",") {
			if n, err := strconv.Atoi(strings.TrimSpace(x)); err == nil {
				out = append(out, n)
			}
		}
		return out
	}
	for _, p := range strings.Split(rule, ";") {
		k, v, _ := strings.Cut(p, "=")
		v = strings.ToUpper(strings.TrimSpace(v))
		switch strings.ToUpper(k) {
		case "FREQ":
			freq = v
		case "INTERVAL":
			if n, err := strconv.Atoi(v); err == nil && n > 0 {
				interval = n
			}
		case "COUNT":
			count, _ = strconv.Atoi(v)
		case "UNTIL":
			if t, day, ok := parseTime(v, start.Location()); ok {
				if day {
					t = t.Add(24*time.Hour - time.Second)
				}
				last = t
			}
		case "BYDAY":
			for _, x := range strings.Split(v, ",") {
				if len(x) < 2 {
					continue
				}
				if d, ok := weekdays[x[len(x)-2:]]; ok {
					n, _ := strconv.Atoi(x[:len(x)-2])
					byDay = append(byDay, weekdayRule{n, d})
				}
			}
		case "BYMONTHDAY":
			byMonthDay = ints(v)
		case "BYMONTH":
			byMonth = ints(v)
		case "BYSETPOS":
			bySetPos = ints(v)
		case "WKST":
			if d, ok := weekdays[v]; ok {
				wkst = d
			}
		}
	}
	y, m, d := start.Date()
	at := func(y int, m time.Month, d int) time.Time {
		h, mi, s := start.Clock()
		return time.Date(y, m, d, h, mi, s, 0, start.Location())
	}
	monthOK := func(t time.Time) bool { return len(byMonth) == 0 || slices.Contains(byMonth, int(t.Month())) }
	dayOK := func(t time.Time) bool {
		return len(byDay) == 0 || slices.ContainsFunc(byDay, func(w weekdayRule) bool { return w.day == t.Weekday() })
	}
	// inMonth lists the days of a month that the rule names.
	inMonth := func(y int, m time.Month) []time.Time {
		days := time.Date(y, m+1, 0, 0, 0, 0, 0, time.UTC).Day()
		var out []time.Time
		for x := 1; x <= days; x++ {
			t := at(y, m, x)
			if len(byMonthDay) > 0 && !slices.Contains(byMonthDay, x) && !slices.Contains(byMonthDay, x-days-1) {
				continue
			}
			if len(byDay) > 0 && !slices.ContainsFunc(byDay, func(w weekdayRule) bool {
				return w.day == t.Weekday() && (w.n == 0 || w.n > 0 && (x-1)/7+1 == w.n || w.n < 0 && (days-x)/7+1 == -w.n)
			}) {
				continue
			}
			if len(byDay) == 0 && len(byMonthDay) == 0 && x != d {
				continue
			}
			out = append(out, t)
		}
		return out
	}
	var out []time.Time
	n := 0
	for step := 0; step < 40000; step++ {
		var set []time.Time
		var begin time.Time // of the period
		k := step * interval
		switch freq {
		case "DAILY":
			t := at(y, m, d+k)
			begin = t
			if monthOK(t) && dayOK(t) && (len(byMonthDay) == 0 || slices.Contains(byMonthDay, t.Day())) {
				set = []time.Time{t}
			}
		case "WEEKLY":
			back := (int(start.Weekday()) - int(wkst) + 7) % 7
			begin = at(y, m, d-back+7*k)
			for i := range 7 {
				t := at(y, m, d-back+7*k+i)
				if (len(byDay) == 0 && t.Weekday() == start.Weekday() || len(byDay) > 0 && dayOK(t)) && monthOK(t) {
					set = append(set, t)
				}
			}
		case "MONTHLY":
			first := time.Date(y, m+time.Month(k), 1, 0, 0, 0, 0, start.Location())
			begin = first
			if monthOK(first) {
				set = inMonth(first.Year(), first.Month())
			}
		case "YEARLY":
			begin = time.Date(y+k, 1, 1, 0, 0, 0, 0, start.Location())
			months := byMonth
			if len(months) == 0 {
				months = []int{int(m)}
			}
			slices.Sort(months)
			for _, mo := range months {
				set = append(set, inMonth(y+k, time.Month(mo))...)
			}
		default:
			return []time.Time{start}
		}
		if begin.After(until) {
			break
		}
		if len(bySetPos) > 0 {
			var picked []time.Time
			for i, t := range set {
				if slices.Contains(bySetPos, i+1) || slices.Contains(bySetPos, i-len(set)) {
					picked = append(picked, t)
				}
			}
			set = picked
		}
		for _, t := range set {
			if t.Before(start) {
				continue
			}
			if !last.IsZero() && t.After(last) {
				return out
			}
			if n++; count > 0 && n > count {
				return out
			}
			if !t.Before(from) && t.Before(until) {
				out = append(out, t)
			}
		}
	}
	return out
}
