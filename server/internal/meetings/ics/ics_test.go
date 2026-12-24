package ics

import (
	"strings"
	"testing"
	"time"
)

const cal = `BEGIN:VCALENDAR
X-WR-CALNAME:Work
BEGIN:VTIMEZONE
TZID:Odd Zone
BEGIN:DAYLIGHT
TZOFFSETTO:+0300
END:DAYLIGHT
BEGIN:STANDARD
TZOFFSETTO:+0200
END:STANDARD
END:VTIMEZONE
BEGIN:VEVENT
UID:one
SUMMARY:Plan\, with
  Anna
DTSTART;TZID=W. Europe Standard Time:20261228T100000
DTEND;TZID=W. Europe Standard Time:20261228T110000
DESCRIPTION:Join: https://meet.google.com/abc-defg-hij\nBye
ATTENDEE;CN="Anna: Berg";PARTSTAT=ACCEPTED:mailto:anna@example.com
ATTENDEE:mailto:ben@example.com
ATTENDEE;CUTYPE=ROOM;CN=Room 1:mailto:room@example.com
END:VEVENT
BEGIN:VEVENT
UID:weekly
SUMMARY:Standup
DTSTART;TZID=Europe/Berlin:20261005T090000
DURATION:PT15M
RRULE:FREQ=WEEKLY;BYDAY=MO,WE,FR
EXDATE;TZID=Europe/Berlin:20261230T090000
X-GOOGLE-CONFERENCE:https://meet.google.com/std-stan-dup
END:VEVENT
BEGIN:VEVENT
UID:weekly
RECURRENCE-ID;TZID=Europe/Berlin:20270101T090000
SUMMARY:Standup (moved)
DTSTART;TZID=Europe/Berlin:20270101T130000
DTEND;TZID=Europe/Berlin:20270101T131500
END:VEVENT
BEGIN:VEVENT
UID:day
SUMMARY:Off
DTSTART;VALUE=DATE:20261231
END:VEVENT
BEGIN:VEVENT
UID:odd
SUMMARY:Odd
DTSTART;TZID=Odd Zone:20261229T100000
DTEND;TZID=Odd Zone:20261229T103000
STATUS:CANCELLED
END:VEVENT
END:VCALENDAR
`

func TestParse(t *testing.T) {
	berlin, _ := time.LoadLocation("Europe/Berlin")
	from := time.Date(2026, 12, 28, 0, 0, 0, 0, berlin)
	name, es, err := Parse(strings.ReplaceAll(cal, "\n", "\r\n"), from, from.AddDate(0, 0, 7), berlin)
	if err != nil || name != "Work" {
		t.Fatal(name, err)
	}
	var got []string
	for _, e := range es {
		got = append(got, e.Start.In(berlin).Format("01-02 15:04")+" "+e.Title)
	}
	want := "12-28 09:00 Standup|12-28 10:00 Plan, with Anna|12-29 09:00 Odd|12-31 00:00 Off|01-01 13:00 Standup (moved)"
	if strings.Join(got, "|") != want {
		t.Fatalf("got  %s\nwant %s", strings.Join(got, "|"), want)
	}
	if p := es[1]; strings.Join(p.People, ",") != "Anna: Berg,ben@example.com" || !strings.Contains(p.Notes, "hij\nBye") || p.End.Sub(p.Start) != time.Hour {
		t.Fatalf("%+v", p)
	}
	if es[0].URL != "https://meet.google.com/std-stan-dup" || es[0].End.Sub(es[0].Start) != 15*time.Minute || !es[2].Cancelled || !es[3].AllDay {
		t.Fatalf("%+v", es)
	}
	if _, _, err := Parse("<html>", from, from, berlin); err != ErrNotCalendar {
		t.Fatal(err)
	}
}

func TestRepeat(t *testing.T) {
	berlin, _ := time.LoadLocation("Europe/Berlin")
	start := time.Date(2026, 1, 30, 10, 0, 0, 0, berlin) // a Friday
	for _, c := range []struct{ rule, want string }{
		{"FREQ=DAILY;COUNT=3", "26-01-30 26-01-31 26-02-01"},
		{"FREQ=DAILY;INTERVAL=10;UNTIL=20260301", "26-01-30 26-02-09 26-02-19 26-03-01"},
		{"FREQ=WEEKLY;INTERVAL=2;COUNT=3", "26-01-30 26-02-13 26-02-27"},
		{"FREQ=WEEKLY;INTERVAL=2;BYDAY=MO,FR;COUNT=4", "26-01-30 26-02-09 26-02-13 26-02-23"},
		{"FREQ=MONTHLY;COUNT=3", "26-01-30 26-03-30 26-04-30"},
		{"FREQ=MONTHLY;BYDAY=-1FR;COUNT=3", "26-01-30 26-02-27 26-03-27"},
		{"FREQ=MONTHLY;BYDAY=MO,TU,WE,TH,FR;BYSETPOS=-1;COUNT=3", "26-01-30 26-02-27 26-03-31"},
		{"FREQ=MONTHLY;BYMONTHDAY=-1;COUNT=2", "26-01-31 26-02-28"},
		{"FREQ=YEARLY;COUNT=2", "26-01-30 27-01-30"},
		{"FREQ=YEARLY;BYMONTH=3;BYDAY=1MO;COUNT=2", "26-03-02 27-03-01"},
	} {
		var got []string
		for _, x := range repeat(start, c.rule, start, start.AddDate(5, 0, 0)) {
			if h, _, _ := x.Clock(); h != 10 {
				t.Errorf("%s: the clock time moved to %v", c.rule, x)
			}
			got = append(got, x.Format("06-01-02"))
		}
		if strings.Join(got, " ") != c.want {
			t.Errorf("%s: got %s, want %s", c.rule, strings.Join(got, " "), c.want)
		}
	}
}
