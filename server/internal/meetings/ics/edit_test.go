package ics

import (
	"slices"
	"strings"
	"testing"
	"time"
)

var (
	berlin = func() *time.Location { l, _ := time.LoadLocation("Europe/Berlin"); return l }()
	york   = func() *time.Location { l, _ := time.LoadLocation("America/New_York"); return l }()
	now    = time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
)

func ptr[T any](v T) *T { return &v }

func clock(s string, loc *time.Location) time.Time {
	t, err := time.ParseInLocation("2006-01-02 15:04", s, loc)
	if err != nil {
		panic(err)
	}
	return t
}

// dates writes the events of a range as "02.03 09:00 Title".
func dates(t *testing.T, loc *time.Location, from, until string, data ...string) string {
	t.Helper()
	var out []string
	for _, d := range data {
		if d == "" {
			continue
		}
		for _, l := range strings.Split(d, "\r\n") {
			if len(l) > 75 {
				t.Fatalf("a line of %d bytes: %s", len(l), l)
			}
		}
		_, l, err := Parse(d, clock(from+" 00:00", loc), clock(until+" 00:00", loc), loc)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range l {
			at := e.Start.In(loc).Format("02.01 15:04")
			if e.AllDay {
				at = e.Start.Format("02.01") + "-" + e.End.AddDate(0, 0, -1).Format("02.01")
			}
			out = append(out, at+" "+e.Title)
		}
	}
	return strings.Join(out, " | ")
}

func want(t *testing.T, got, want string) {
	t.Helper()
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

// weekly is a series on Mondays at 9 with one date left out (the 16th) and
// one moved (the 23rd, to 13:00). The clocks change on 29 March.
func weekly(t *testing.T) string {
	s := Create("w", Change{Title: ptr("Standup"), Notes: ptr("a, b; c\\d\ne"), Alarms: &[]int{10, 0}, Rule: &Rule{Freq: "WEEKLY", Days: []time.Weekday{time.Monday}, Count: 6},
		When: &When{Start: clock("2026-03-02 09:00", berlin), End: clock("2026-03-02 09:15", berlin), Zone: berlin}}, now)
	s, err := Delete(s, "20260316T080000Z", false, berlin, now)
	if err != nil {
		t.Fatal(err)
	}
	s, _, err = Update(s, "20260323T080000Z", false, Change{When: &When{Start: clock("2026-03-23 13:00", berlin), End: clock("2026-03-23 14:00", berlin)}}, "", berlin, now)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

const series = "02.03 09:00 Standup | 09.03 09:00 Standup | 23.03 13:00 Standup | 30.03 09:00 Standup | 06.04 09:00 Standup"

func TestCreateAndRead(t *testing.T) {
	s := weekly(t)
	want(t, dates(t, berlin, "2026-03-01", "2026-06-01", s), series)
	_, l, _ := Parse(s, now, now.AddDate(0, 1, 0), berlin)
	e := l[0]
	if e.Notes != "a, b; c\\d\ne" || !slices.Equal(e.Alarms, []int{10, 0}) || e.Instance != "20260302T080000Z" || RuleText(e.Rule, berlin) != "every week on mon, 6 times" {
		t.Fatalf("%+v", e)
	}
	if e = l[2]; e.Instance != "20260323T080000Z" || e.Rule != "" || e.End.Sub(e.Start) != time.Hour {
		t.Fatalf("%+v", e)
	}
	for _, w := range []string{"TZID:Europe/Berlin", "RRULE:FREQ=YEARLY;BYMONTH=3;BYDAY=-1SU", "RRULE:FREQ=YEARLY;BYMONTH=10;BYDAY=-1SU", "TZOFFSETFROM:+0100", "TZOFFSETTO:+0200",
		"DTSTART:20260329T020000", "DTSTART:20251026T030000"} {
		if !strings.Contains(s, w) {
			t.Errorf("no %q in\n%s", w, s)
		}
	}
	// A reader that does not know the name of the zone uses the offsets.
	if z := zoneComp(berlin, clock("2026-07-01 00:00", berlin)).String(); !strings.Contains(z, "BEGIN:DAYLIGHT") || !strings.Contains(z, "BEGIN:STANDARD") {
		t.Fatal(z)
	}
	if z := zoneComp(time.FixedZone("X", 19800), now).String(); !strings.Contains(z, "TZOFFSETTO:+0530") || strings.Contains(z, "RRULE") {
		t.Fatal(z)
	}
}

func TestUpdateOneDate(t *testing.T) {
	s, next, err := Update(weekly(t), "20260330T070000Z", false, Change{Title: ptr("Long one"), Location: ptr("Room 1")}, "", berlin, now)
	if err != nil || next != "" {
		t.Fatal(next, err)
	}
	want(t, dates(t, berlin, "2026-03-01", "2026-06-01", s), strings.Replace(series, "30.03 09:00 Standup", "30.03 09:00 Long one", 1))
	// Again: the date has its own entry now.
	s, _, _ = Update(s, "20260330T070000Z", false, Change{Title: ptr("Short one")}, "", berlin, now)
	if n := strings.Count(s, "RECURRENCE-ID"); n != 2 || !strings.Contains(s, "Room 1") {
		t.Fatal(n, s)
	}
	for _, x := range []string{"20260316T080000Z", "20260317T080000Z", "20260413T070000Z", "", "nonsense"} {
		if _, _, err := Update(weekly(t), x, false, Change{Title: ptr("x")}, "", berlin, now); err != ErrNoDate {
			t.Errorf("%q: %v", x, err)
		}
	}
}

// The rule of such a series is not understood, so only its first date is known.
func TestASeriesWithAnUnknownRuleHasNoOtherDate(t *testing.T) {
	s := strings.Replace(weekly(t), "FREQ=WEEKLY", "FREQ=HOURLY", 1)
	if _, _, err := Update(s, "20260309T080000Z", false, Change{Title: ptr("x")}, "", berlin, now); err != ErrNoDate {
		t.Fatal(err)
	}
	if _, _, err := Update(s, "20260302T080000Z", false, Change{Title: ptr("x")}, "", berlin, now); err != nil {
		t.Fatal(err)
	}
}

func TestUpdateFuture(t *testing.T) {
	// The words change from the 9th on; what was left out or moved stays so.
	old, next, err := Update(weekly(t), "20260309T080000Z", true, Change{Title: ptr("Daily")}, "new", berlin, now)
	if err != nil {
		t.Fatal(err)
	}
	want(t, dates(t, berlin, "2026-03-01", "2026-06-01", old), "02.03 09:00 Standup")
	want(t, dates(t, berlin, "2026-03-01", "2026-06-01", next), "09.03 09:00 Daily | 23.03 13:00 Daily | 30.03 09:00 Daily | 06.04 09:00 Daily")
	if strings.Contains(next, "UID:w") || strings.Count(next, "UID:new") != 2 || !strings.Contains(next, "COUNT=5") || strings.Contains(old, "COUNT") {
		t.Fatal(next)
	}
	// To Tuesday at ten: the gap and the moved date go along.
	_, next, err = Update(weekly(t), "20260309T080000Z", true, Change{When: &When{Start: clock("2026-03-10 10:00", berlin), End: clock("2026-03-10 10:30", berlin)}}, "new", berlin, now)
	if err != nil {
		t.Fatal(err)
	}
	want(t, dates(t, berlin, "2026-03-01", "2026-06-01", next), "10.03 10:00 Standup | 23.03 13:00 Standup | 31.03 10:00 Standup | 07.04 10:00 Standup")
	// From a moved date on: its own time stays, the others keep theirs.
	_, next, _ = Update(weekly(t), "20260323T080000Z", true, Change{Title: ptr("New")}, "new", berlin, now)
	want(t, dates(t, berlin, "2026-03-01", "2026-06-01", next), "23.03 13:00 New | 30.03 09:00 New | 06.04 09:00 New")
	// From the first date on there is only one series.
	s, next, _ := Update(weekly(t), "20260302T080000Z", true, Change{Rule: &Rule{Freq: "DAILY", Count: 2}}, "new", berlin, now)
	want(t, dates(t, berlin, "2026-03-01", "2026-06-01", s, next), "02.03 09:00 Standup | 03.03 09:00 Standup")
}

// A series keeps all its dates when it moves, however its rule says the end.
func TestAMovedSeriesKeepsItsLastDate(t *testing.T) {
	timed := func(from, to string) *When {
		return &When{Start: clock(from, berlin), End: clock(to, berlin), Zone: berlin}
	}
	days := func(from, to string) *When {
		return &When{AllDay: true, Start: clock(from+" 00:00", berlin), End: clock(to+" 00:00", berlin)}
	}
	at9 := timed("2026-03-16 09:00", "2026-03-16 09:30")
	const utc = "DTSTART:20260316T233000Z\r\nDTEND:20260316T234500Z" // the 17th in Berlin
	for name, c := range map[string]struct {
		when  *When
		start string // instead of the lines of when
		end   string
		to    *When
		want  string
	}{
		"the end of the last day, a day later":    {at9, "", "20260330T215959Z", timed("2026-03-17 10:00", "2026-03-17 10:30"), "17.03 10:00 | 24.03 10:00 | 31.03 10:00"},
		"the last start, an hour later":           {at9, "", "20260330T070000Z", timed("2026-03-16 10:00", "2026-03-16 10:30"), "16.03 10:00 | 23.03 10:00 | 30.03 10:00"},
		"the last start, a day earlier":           {at9, "", "20260330T070000Z", timed("2026-03-15 09:00", "2026-03-15 09:30"), "15.03 09:00 | 22.03 09:00 | 29.03 09:00"},
		"an end before the time of its day":       {at9, "", "20260330T060000Z", timed("2026-03-17 09:00", "2026-03-17 09:30"), "17.03 09:00 | 24.03 09:00"},
		"whole days":                              {days("2026-03-16", "2026-03-16"), "", "20260330", days("2026-03-17", "2026-03-18"), "17.03-18.03 | 24.03-25.03 | 31.03-01.04"},
		"times that become days":                  {at9, "", "20260330T215959Z", days("2026-03-17", "2026-03-17"), "17.03-17.03 | 24.03-24.03 | 31.03-31.03"},
		"days that become times":                  {days("2026-03-16", "2026-03-16"), "", "20260330", timed("2026-03-16 22:00", "2026-03-16 23:00"), "16.03 22:00 | 23.03 22:00 | 30.03 22:00"},
		"a series in UTC gets the zone it was in": {at9, utc, "20260330T233000Z", timed("2026-03-18 10:00", "2026-03-18 11:00"), "18.03 10:00 | 25.03 10:00 | 01.04 10:00"},
	} {
		s := Create("m", Change{Title: ptr("M"), When: c.when}, now)
		if c.start != "" {
			i, j := strings.Index(s, "DTSTART;TZID"), strings.Index(s, "SEQUENCE")
			s = s[:i] + c.start + "\r\n" + s[j:]
		}
		s = strings.Replace(s, "END:VEVENT", "RRULE:FREQ=WEEKLY;BYDAY=MO;UNTIL="+c.end+"\r\nEND:VEVENT", 1)
		_, l, err := Parse(s, now, now.AddDate(1, 0, 0), berlin)
		if err != nil || len(l) == 0 {
			t.Fatal(name, err, s)
		}
		got, _, err := Update(s, l[0].Instance, true, Change{When: c.to}, "", berlin, now)
		if err != nil {
			t.Fatal(name, err)
		}
		if d := strings.ReplaceAll(dates(t, berlin, "2026-03-01", "2027-03-01", got), " M", ""); d != c.want {
			t.Errorf("%s:\n got %s\nwant %s", name, d, c.want)
		}
		// RFC 5545, 3.3.10: the end has the kind of the start.
		if _, until, _ := strings.Cut(got, "UNTIL="); strings.Contains(until[:len("20260330T")], "T") == c.to.AllDay {
			t.Errorf("%s: UNTIL=%s", name, until[:16])
		}
	}
}

func TestUpdateDaysOfMonth(t *testing.T) {
	make := func(rule string) string {
		s := Create("m", Change{Title: ptr("M"), When: &When{AllDay: true, Start: clock("2026-03-10 00:00", berlin), End: clock("2026-03-11 00:00", berlin)}}, now)
		return strings.Replace(s, "END:VEVENT", "RRULE:"+rule+"\r\nEND:VEVENT", 1)
	}
	to := Change{When: &When{AllDay: true, Start: clock("2026-03-25 00:00", berlin), End: clock("2026-03-25 00:00", berlin)}}
	for rule, w := range map[string]string{"FREQ=MONTHLY;BYDAY=2TU": "25.03-25.03 M | 22.04-22.04 M", "FREQ=MONTHLY;BYMONTHDAY=10": "25.03-25.03 M | 25.04-25.04 M", "FREQ=MONTHLY": "25.03-25.03 M | 25.04-25.04 M"} {
		s := make(rule)
		if !strings.HasPrefix(dates(t, berlin, "2026-03-01", "2026-05-01", s), "10.03-11.03 M | ") {
			t.Fatal(dates(t, berlin, "2026-03-01", "2026-05-01", s))
		}
		s, _, err := Update(s, "20260310", true, to, "", berlin, now)
		if err != nil {
			t.Fatal(err)
		}
		if got := dates(t, berlin, "2026-03-01", "2026-05-01", s); got != w {
			t.Errorf("%s: %s, want %s", rule, got, w)
		}
	}
	s, err := Delete(make("FREQ=MONTHLY"), "20260410", true, berlin, now)
	if err != nil || !strings.Contains(s, "UNTIL=20260409") {
		t.Fatal(s, err)
	}
	want(t, dates(t, berlin, "2026-03-01", "2027-05-01", s), "10.03-11.03 M")
}

func TestDelete(t *testing.T) {
	s, err := Delete(weekly(t), "20260323T080000Z", false, berlin, now) // the moved one
	if err != nil {
		t.Fatal(err)
	}
	want(t, dates(t, berlin, "2026-03-01", "2026-06-01", s), strings.Replace(series, "23.03 13:00 Standup | ", "", 1))
	s, _ = Delete(weekly(t), "20260330T070000Z", true, berlin, now)
	want(t, dates(t, berlin, "2026-03-01", "2026-06-01", s), "02.03 09:00 Standup | 09.03 09:00 Standup | 23.03 13:00 Standup")
	if s, err := Delete(weekly(t), "20260302T080000Z", true, berlin, now); s != "" || err != nil {
		t.Fatal(s, err)
	}
	if _, err := Delete(weekly(t), "20260303T080000Z", false, berlin, now); err != ErrNoDate {
		t.Fatal(err)
	}
	one := Create("o", Change{Title: ptr("One"), When: &When{Start: now, End: now.Add(time.Hour)}}, now)
	if s, err := Delete(one, "", false, berlin, now); s != "" || err != nil {
		t.Fatal(s, err)
	}
}

// An event keeps the zone of the place where it is, and everything that
// Acorn does not know.
func TestUpdateKeepsTheRest(t *testing.T) {
	const in = "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nX-ODD;A=\"b:c\":1\r\nBEGIN:VEVENT\r\nUID:k\r\nDTSTART;TZID=America/New_York:20260310T090000\r\nDURATION:PT45M\r\nSUMMARY:Call\r\n" +
		"ATTENDEE;PARTSTAT=ACCEPTED;CN=\"Kim, Lee\":mailto:kim@example.com\r\nX-APPLE-TRAVEL;X=1:PT30M\r\nSEQUENCE:4\r\nBEGIN:VALARM\r\nTRIGGER:-PT1H\r\nEND:VALARM\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"
	s, _, err := Update(in, "", false, Change{When: &When{Start: clock("2026-03-11 16:00", berlin), End: clock("2026-03-11 17:00", berlin), Zone: berlin}, URL: ptr("https://x.test/\r\nBEGIN:VEVENT"),
		Notes: ptr("x\r\nEND:VEVENT")}, "", berlin, now)
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range []string{"X-ODD;A=\"b:c\":1", "DTSTART;TZID=America/New_York:20260311T110000", "DTEND;TZID=America/New_York:20260311T120000", "X-APPLE-TRAVEL;X=1:PT30M", "SEQUENCE:5", "TRIGGER:-PT1H",
		"URL:https://x.test/BEGIN:VEVENT", `DESCRIPTION:x\nEND:VEVENT`} {
		if !strings.Contains(s, w+"\r\n") {
			t.Errorf("no %q in\n%s", w, s)
		}
	}
	if n := strings.Count(s, "\r\nBEGIN:VEVENT"); n != 1 {
		t.Fatalf("%d events", n)
	}
	_, l, _ := Parse(s, now, now.AddDate(0, 1, 0), york)
	if len(l) != 1 || l[0].Attendees[0] != (Person{"Kim, Lee", "kim@example.com", "ACCEPTED"}) {
		t.Fatalf("%+v", l)
	}
	for _, bad := range []string{"", "<html>", "BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\nEND:VCALENDAR", "END:VCALENDAR"} {
		if _, _, err := Update(bad, "", false, Change{}, "", berlin, now); err == nil {
			t.Errorf("%q was read", bad)
		}
	}
}

func TestRuleText(t *testing.T) {
	for in, w := range map[string]string{"FREQ=WEEKLY;INTERVAL=2;BYDAY=MO,TH;UNTIL=20261231T225959Z": "every 2 weeks on mon, thu until 2026-12-31", "FREQ=YEARLY": "every year", "FREQ=SECONDLY": "in a way of its own"} {
		if got := RuleText(in, berlin); got != w {
			t.Errorf("%s: %s", in, got)
		}
	}
	if got := RuleText("FREQ=WEEKLY;UNTIL=20260421T035959Z", york); got != "every week until 2026-04-20" {
		t.Error("the last day is the one of the user:", got)
	}
}

func TestTheEndOfARuleHasTheKindOfTheStart(t *testing.T) {
	last := clock("2026-03-16 00:00", berlin)
	weekly := Change{Rule: &Rule{Freq: "WEEKLY", Interval: 1, Last: last}}
	for name, c := range map[string]struct {
		when       *When
		until, all string
	}{
		"whole days": {&When{AllDay: true, Start: clock("2026-03-02 00:00", berlin), End: clock("2026-03-02 00:00", berlin)}, "UNTIL=20260316\r\n", "02.03-02.03  | 09.03-09.03  | 16.03-16.03 "},
		"times":      {&When{Start: clock("2026-03-02 22:00", berlin), End: clock("2026-03-02 23:00", berlin), Zone: berlin}, "UNTIL=20260316T225959Z\r\n", "02.03 22:00  | 09.03 22:00  | 16.03 22:00 "},
	} {
		// The event does not repeat, and then only its rule changes.
		s, _, err := Update(Create("r", Change{When: c.when}, now), "", true, weekly, "", berlin, now)
		if err != nil {
			t.Fatal(name, err)
		}
		if !strings.Contains(s, c.until) {
			t.Errorf("%s: no %q in\n%s", name, c.until, s)
		}
		want(t, dates(t, berlin, "2026-03-01", "2026-06-01", s), c.all)
	}
}
