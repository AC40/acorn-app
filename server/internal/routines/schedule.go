package routines

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/robfig/cron/v3"

	"acorn/internal/domain"
)

var parser = cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow | cron.Descriptor)

// MinInterval is the shortest interval allowed.
const MinInterval = 60 * time.Second

// Validate checks a schedule.
func Validate(s domain.Schedule) error {
	switch s.Type {
	case domain.ScheduleCron:
		if _, err := parser.Parse(s.Cron); err != nil {
			return fmt.Errorf("the cron expression %q is not valid: %v", s.Cron, err)
		}
		if _, err := location(s.Timezone); err != nil {
			return err
		}
	case domain.ScheduleInterval:
		if time.Duration(s.EverySeconds)*time.Second < MinInterval {
			return fmt.Errorf("the interval must be at least %d seconds", int(MinInterval.Seconds()))
		}
	case domain.ScheduleOnce:
		if s.At == nil {
			return errors.New("a one-time schedule needs \"at\"")
		}
	default:
		return fmt.Errorf("schedule type must be cron, interval or once")
	}
	return nil
}

func location(tz string) (*time.Location, error) {
	if tz == "" {
		return time.UTC, nil
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return nil, fmt.Errorf("unknown time zone %q", tz)
	}
	return loc, nil
}

// Next returns the next run strictly after `after`, or nil when the
// schedule will not run again. last is the previous run (for intervals).
func Next(s domain.Schedule, after time.Time, last *time.Time) *time.Time {
	switch s.Type {
	case domain.ScheduleCron:
		sched, err := parser.Parse(s.Cron)
		if err != nil {
			return nil
		}
		loc, err := location(s.Timezone)
		if err != nil {
			return nil
		}
		t := nextCron(sched, after, loc)
		if t.IsZero() {
			return nil
		}
		t = t.UTC()
		return &t
	case domain.ScheduleInterval:
		step := time.Duration(s.EverySeconds) * time.Second
		if step < MinInterval {
			return nil
		}
		var t time.Time
		if last == nil {
			t = after.Add(step)
		} else {
			t = last.Add(step)
			if !t.After(after) {
				// Missed runs are skipped, not caught up.
				t = after.Add(step - after.Sub(t)%step)
			}
		}
		t = t.UTC().Truncate(time.Second)
		return &t
	case domain.ScheduleOnce:
		if s.At == nil || !s.At.After(after) {
			return nil
		}
		t := s.At.UTC()
		return &t
	}
	return nil
}

// nextCron is the next time of a cron schedule. A schedule for certain hours
// runs once on each of its days, also when the clocks change: a time that the
// clocks jump over comes right after the jump, and one that comes twice counts
// the first time. A schedule for every hour goes on by real time.
func nextCron(sched cron.Schedule, after time.Time, loc *time.Location) time.Time {
	spec, ok := sched.(*cron.SpecSchedule)
	const everyHour = 1<<24 - 1
	if !ok || spec.Hour&everyHour == everyHour {
		return sched.Next(after.In(loc))
	}
	if spec.Location != time.Local { // TZ= in the expression
		loc = spec.Location
	}
	clock := *spec
	clock.Location = time.UTC // the hands of the clock, as if they never jumped
	local := after.In(loc)
	at := time.Date(local.Year(), local.Month(), local.Day(), local.Hour(), local.Minute(), local.Second(), 0, time.UTC)
	var best time.Time
	for n := clock.Next(at.Add(-3 * time.Hour)); !n.IsZero(); n = clock.Next(n) {
		if !best.IsZero() && n.After(at) && n.Sub(at) > best.Sub(after)+3*time.Hour {
			break
		}
		if t := onClock(n, loc); t.After(after) && (best.IsZero() || t.Before(best)) {
			best = t
		}
	}
	return best
}

// onClock is the first moment at which the clock in loc shows n, or, when the
// clock jumps over n, the moment as long after the jump as n is in the gap.
func onClock(n time.Time, loc *time.Location) time.Time {
	_, before := n.Add(-24 * time.Hour).In(loc).Zone()
	_, later := n.Add(24 * time.Hour).In(loc).Zone()
	for _, offset := range []int{max(before, later), min(before, later)} {
		t := n.Add(-time.Duration(offset) * time.Second)
		if _, o := t.In(loc).Zone(); o == offset {
			return t
		}
	}
	return n.Add(-time.Duration(before) * time.Second)
}

// Human describes a schedule in plain words, e.g. "Every 4 hours".
func Human(s domain.Schedule) string {
	switch s.Type {
	case domain.ScheduleInterval:
		return "Every " + every(units(time.Duration(s.EverySeconds)*time.Second))
	case domain.ScheduleOnce:
		if s.At == nil {
			return "Once"
		}
		return "Once on " + s.At.UTC().Format("Jan 2, 2006 at 15:04") + " UTC"
	case domain.ScheduleCron:
		h := humanCron(s.Cron)
		if s.Timezone != "" && s.Timezone != "UTC" && h != "" && strings.Contains(h, ":") {
			h += " (" + s.Timezone + ")"
		}
		if h == "" {
			h = "Cron " + s.Cron
		}
		return h
	}
	return ""
}

// units is a duration in the largest unit that fits evenly.
func units(d time.Duration) (n int, unit string) {
	switch {
	case d%(24*time.Hour) == 0:
		return int(d / (24 * time.Hour)), "day"
	case d%time.Hour == 0:
		return int(d / time.Hour), "hour"
	case d%time.Minute == 0:
		return int(d / time.Minute), "minute"
	}
	return int(d / time.Second), "second"
}

// count is "1 hour", "2 hours".
func count(n int, unit string) string {
	if n == 1 {
		return "1 " + unit
	}
	return strconv.Itoa(n) + " " + unit + "s"
}

// every is what follows "Every": "hour", "2 hours".
func every(n int, unit string) string {
	if n == 1 {
		return unit
	}
	return count(n, unit)
}

var weekdays = []string{"Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"}

// humanCron handles the common shapes and returns "" for the rest.
func humanCron(expr string) string {
	switch strings.TrimSpace(expr) {
	case "@hourly":
		return "Every hour"
	case "@daily", "@midnight":
		return "Every day at 00:00"
	case "@weekly":
		return "Every Sunday at 00:00"
	case "@monthly":
		return "On the 1st of every month at 00:00"
	case "@yearly", "@annually":
		return "Every year on January 1 at 00:00"
	}
	f := strings.Fields(expr)
	if len(f) != 5 {
		return ""
	}
	min, hour, dom, mon, dow := f[0], f[1], f[2], f[3], f[4]
	if mon != "*" {
		return ""
	}
	// Every N minutes / hours.
	if strings.HasPrefix(min, "*/") && hour == "*" && dom == "*" && dow == "*" {
		if n, err := strconv.Atoi(min[2:]); err == nil {
			return "Every " + every(n, "minute")
		}
	}
	if min == "*" && hour == "*" && dom == "*" && dow == "*" {
		return "Every minute"
	}
	m, errM := strconv.Atoi(min)
	if errM != nil {
		return ""
	}
	if hour == "*" && dom == "*" && dow == "*" {
		return fmt.Sprintf("Every hour at :%02d", m)
	}
	if strings.HasPrefix(hour, "*/") && dom == "*" && dow == "*" {
		if n, err := strconv.Atoi(hour[2:]); err == nil {
			if m == 0 {
				return "Every " + every(n, "hour")
			}
			return fmt.Sprintf("Every %s at :%02d", every(n, "hour"), m)
		}
	}
	h, errH := strconv.Atoi(hour)
	if errH != nil {
		// List of hours, e.g. 8,12,18.
		if dom == "*" && dow == "*" && strings.Contains(hour, ",") {
			var times []string
			for _, p := range strings.Split(hour, ",") {
				hh, err := strconv.Atoi(p)
				if err != nil {
					return ""
				}
				times = append(times, fmt.Sprintf("%02d:%02d", hh, m))
			}
			return "Every day at " + strings.Join(times, ", ")
		}
		return ""
	}
	at := fmt.Sprintf("%02d:%02d", h, m)
	switch {
	case dom == "*" && dow == "*":
		return "Every day at " + at
	case dom == "*" && (dow == "1-5" || dow == "MON-FRI"):
		return "Weekdays at " + at
	case dom == "*" && (dow == "0,6" || dow == "6,0" || dow == "SAT,SUN"):
		return "Weekends at " + at
	case dom == "*":
		var days []string
		for _, p := range strings.Split(dow, ",") {
			d, err := strconv.Atoi(p)
			if err != nil || d < 0 || d > 7 {
				return ""
			}
			days = append(days, weekdays[d%7])
		}
		return "Every " + strings.Join(days, ", ") + " at " + at
	case dow == "*":
		d, err := strconv.Atoi(dom)
		if err != nil {
			return ""
		}
		return fmt.Sprintf("On the %s of every month at %s", ordinal(d), at)
	}
	return ""
}

func ordinal(n int) string {
	suffix := "th"
	switch {
	case n%100 >= 11 && n%100 <= 13:
	case n%10 == 1:
		suffix = "st"
	case n%10 == 2:
		suffix = "nd"
	case n%10 == 3:
		suffix = "rd"
	}
	return strconv.Itoa(n) + suffix
}
