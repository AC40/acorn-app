package ics

import (
	"fmt"
	"slices"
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
		{"FREQ=YEARLY;BYDAY=20MO;COUNT=2", "26-05-18 27-05-17"},
		{"FREQ=YEARLY;BYDAY=-1FR;COUNT=2", "26-12-25 27-12-31"},
		{"FREQ=YEARLY;BYDAY=MO;COUNT=5", "26-02-02 26-02-09 26-02-16 26-02-23 26-03-02"},
		{"FREQ=YEARLY;BYMONTHDAY=31;COUNT=3", "26-01-31 26-03-31 26-05-31"},
		{"FREQ=YEARLY;BYWEEKNO=5;BYDAY=FR;COUNT=2", "26-01-30 27-01-30"},
		{"FREQ=WEEKLY;INTERVAL=2;BYDAY=SU,MO;WKST=SU;COUNT=4", "26-02-08 26-02-09 26-02-22 26-02-23"},
		{"FREQ=DAILY;BYMONTH=2;BYDAY=SA;COUNT=2", "26-02-07 26-02-14"},
		{"FREQ=HOURLY;COUNT=2", "26-01-30"},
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

// A zone that only the calendar knows: its own rules say when the clocks
// change.
func TestZoneOfTheCalendar(t *testing.T) {
	const head = "BEGIN:VCALENDAR\nBEGIN:VTIMEZONE\nTZID:%s\n" +
		"BEGIN:STANDARD\nDTSTART:19700101T000000\nTZOFFSETTO:+0000\nEND:STANDARD\n" + // the past
		"BEGIN:STANDARD\nDTSTART:%s\nTZOFFSETTO:%s\nRRULE:%s\nEND:STANDARD\n" +
		"BEGIN:DAYLIGHT\nDTSTART:%s\nTZOFFSETTO:%s\nRRULE:%s\nEND:DAYLIGHT\nEND:VTIMEZONE\n" +
		"BEGIN:VEVENT\nUID:a\nSUMMARY:A\nDTSTART;TZID=\"%s\":%s\nDTEND;TZID=\"%s\":%s\nEND:VEVENT\nEND:VCALENDAR\n"
	zones := map[string][]any{
		"berlin": {"(UTC+01:00) My Office", "16010101T030000", "+0100", "FREQ=YEARLY;BYDAY=-1SU;BYMONTH=10", "16010101T020000", "+0200", "FREQ=YEARLY;BYDAY=-1SU;BYMONTH=3"},
		"us":     {"Customized Time Zone", "20071104T020000", "-0500", "FREQ=YEARLY;BYDAY=SU;BYMONTHDAY=1,2,3,4,5,6,7;BYMONTH=11", "20070311T020000", "-0400", "FREQ=YEARLY;BYDAY=2SU;BYMONTH=3"},
	}
	for _, c := range []struct{ zone, local, utc string }{
		{"berlin", "20260715T100000", "2026-07-15T08:00:00Z"}, {"berlin", "20261215T100000", "2026-12-15T09:00:00Z"},
		{"berlin", "20260328T100000", "2026-03-28T09:00:00Z"}, {"berlin", "20260329T100000", "2026-03-29T08:00:00Z"},
		{"us", "20260715T100000", "2026-07-15T14:00:00Z"}, {"us", "20261101T100000", "2026-11-01T15:00:00Z"}, {"us", "20261031T100000", "2026-10-31T14:00:00Z"},
	} {
		z := zones[c.zone]
		data := fmt.Sprintf(head, append(slices.Clone(z), z[0], c.local, z[0], c.local)...)
		_, es, err := Parse(data, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC), time.UTC)
		if err != nil || len(es) != 1 {
			t.Fatalf("%v: %d events, %v", c, len(es), err)
		}
		if got := es[0].Start.UTC().Format(time.RFC3339); got != c.utc {
			t.Errorf("%s in %s: %s, want %s", c.local, c.zone, got, c.utc)
		}
	}
	for name, zone := range windowsZones {
		if _, err := time.LoadLocation(zone); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestLengthsAndExtraDates(t *testing.T) {
	berlin, _ := time.LoadLocation("Europe/Berlin")
	from := time.Date(2026, 3, 23, 0, 0, 0, 0, berlin)
	for _, c := range []struct{ name, event, want string }{
		{"an end before the start does not count", "DTSTART:20260324T100000\nDTEND:20260324T090000", "24 10:00-24 10:00"},
		{"no end and no length", "DTSTART:20260324T100000", "24 10:00-24 10:00"},
		{"whole days over a change of the clock", "DTSTART;VALUE=DATE:20260328\nDTEND;VALUE=DATE:20260330", "28 00:00-30 00:00"},
		{"dates beside the first one", "DTSTART:20260324T100000\nDURATION:PT1H\nRDATE:20260326T120000,20260327T120000/PT2H", "24 10:00-24 11:00|26 12:00-26 13:00|27 12:00-27 13:00"},
		{"an alarm is not the event", "DTSTART:20260324T100000\nDURATION:PT1H\nBEGIN:VALARM\nDURATION:PT5M\nEND:VALARM", "24 10:00-24 11:00"},
		{"it began before the time that is asked for", "DTSTART:20260322T230000\nDURATION:PT2H", "22 23:00-23 01:00"},
	} {
		_, es, err := Parse("BEGIN:VCALENDAR\nBEGIN:VEVENT\nUID:a\n"+c.event+"\nEND:VEVENT\nEND:VCALENDAR", from, from.AddDate(0, 0, 7), berlin)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, e := range es {
			got = append(got, e.Start.Format("02 15:04")+"-"+e.End.Format("02 15:04"))
		}
		if strings.Join(got, "|") != c.want {
			t.Errorf("%s: got %s, want %s", c.name, strings.Join(got, "|"), c.want)
		}
	}
}

// What strangers write is not always complete.
func TestAnUntidyCalendar(t *testing.T) {
	event := func(uid string) string { return "BEGIN:VEVENT\nUID:" + uid + "\nDTSTART:20260324T100000Z\n" }
	for name, c := range map[string]struct {
		text, want string
		err        error
	}{
		"it breaks off in an event":             {"BEGIN:VCALENDAR\n" + event("a") + "END:VEVENT\n" + event("b"), "a", nil},
		"an event without an end":               {"BEGIN:VCALENDAR\n" + event("a") + event("b") + "END:VEVENT\nEND:VCALENDAR", "b", nil},
		"an end without a beginning":            {"BEGIN:VCALENDAR\nEND:VTODO\n" + event("a") + "END:VEVENT\nEND:VCALENDAR", "a", nil},
		"two calendars, one after the other":    {"BEGIN:VCALENDAR\n" + event("a") + "END:VEVENT\nEND:VCALENDAR\nBEGIN:VCALENDAR\n" + event("b") + "END:VEVENT\nEND:VCALENDAR", "a b", nil},
		"a mark at the start of the file":       {"\ufeffBEGIN:VCALENDAR\n" + event("a") + "END:VEVENT\nEND:VCALENDAR", "a", nil},
		"parts in parts in parts, without end":  {"BEGIN:VCALENDAR\n" + strings.Repeat("BEGIN:X\n", 1000), "", ErrNotCalendar},
		"the word is there, but not a calendar": {"<p>BEGIN:VCALENDAR</p>", "", ErrNotCalendar},
	} {
		_, es, err := Parse(c.text, time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC), time.UTC)
		var got []string
		for _, e := range es {
			got = append(got, e.UID)
		}
		if strings.Join(got, " ") != c.want || err != c.err {
			t.Errorf("%s: %q %v", name, got, err)
		}
	}
}

// A change finds a date by the name that the list gave it, whatever zones the
// calendar describes.
func TestAChangeFindsTheDateThatWasListed(t *testing.T) {
	zone := func(offset string) string {
		return "BEGIN:VTIMEZONE\nTZID:Office\nBEGIN:STANDARD\nTZOFFSETTO:" + offset + "\nEND:STANDARD\nEND:VTIMEZONE\n"
	}
	for name, c := range map[string]struct{ head, zone string }{
		"times without a zone, in a calendar with one": {"X-WR-TIMEZONE:America/New_York\n", ""},
		"a zone that is there twice":                   {zone("+0300") + zone("+0500"), ";TZID=Office"},
	} {
		data := "BEGIN:VCALENDAR\n" + c.head + "BEGIN:VEVENT\nUID:a\nDTSTART" + c.zone + ":20260302T100000\nRRULE:FREQ=WEEKLY;COUNT=3\nEND:VEVENT\nEND:VCALENDAR\n"
		_, l, err := Parse(data, now, now.AddDate(0, 2, 0), berlin)
		if err != nil || len(l) != 3 {
			t.Fatal(name, l, err)
		}
		if data, err = Delete(data, l[1].Instance, false, berlin, now); err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if _, l, _ = Parse(data, now, now.AddDate(0, 2, 0), berlin); len(l) != 2 {
			t.Errorf("%s: %d dates are left", name, len(l))
		}
	}
}
