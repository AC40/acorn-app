package acorntools

import (
	"slices"
	"strings"
	"testing"
	"time"

	"acorn/internal/domain"
	"acorn/internal/engine"
)

func TestMarkedCountsLikeTheApps(t *testing.T) {
	r := func(start, length int) domain.TextRange { return domain.TextRange{Start: start, Length: length} }
	for _, c := range []struct {
		text   string
		ranges []domain.TextRange
		want   string
	}{
		{"the wifi code", nil, "the wifi code"},
		{"the wifi code", []domain.TextRange{r(4, 4)}, "the [[wifi]] code"},
		{"the wifi code", []domain.TextRange{r(4, 4), r(9, 4)}, "the [[wifi]] [[code]]"},
		{"🦓🦓 wifi 🦓 code", []domain.TextRange{r(5, 4), r(13, 4)}, "🦓🦓 [[wifi]] 🦓 [[code]]"},
		{"the wifi code", []domain.TextRange{r(4, 4), r(5, 2)}, "the [[wifi]] code"},
		{"wifi", []domain.TextRange{r(0, 99)}, "[[wifi]]"},
	} {
		if got := marked(c.text, c.ranges); got != c.want {
			t.Errorf("%q %v: %q, want %q", c.text, c.ranges, got, c.want)
		}
	}
}

func zone(t *testing.T, name string) *time.Location {
	t.Helper()
	l, err := time.LoadLocation(name)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func TestScheduleOnceReadsLocalTimes(t *testing.T) {
	berlin := zone(t, "Europe/Berlin")
	for _, c := range []struct{ at, zone, want string }{
		{"2031-07-01T15:00", "", "2031-07-01T13:00:00Z"},
		{"2031-01-01 15:00:30", "", "2031-01-01T14:00:30Z"},
		{" 2031-07-01T15:00 ", "Asia/Tokyo", "2031-07-01T06:00:00Z"},
		{"2031-07-01T15:00:00-05:00", "Asia/Tokyo", "2031-07-01T20:00:00Z"},
		{"", "", ""},
		{"tomorrow", "", ""},
		{"2031-02-30T10:00", "", ""},
		{"2031-07-01T15:00", "Berlin", ""},
	} {
		s, err := scheduleArg{Type: domain.ScheduleOnce, At: c.at, Timezone: c.zone}.resolve(berlin)
		if c.want == "" {
			if err == nil {
				t.Errorf("%q %q: accepted as %v", c.at, c.zone, s.At)
			}
			continue
		}
		if err != nil || s.At.Format(time.RFC3339) != c.want || s.Timezone != "" {
			t.Errorf("%q %q: %+v %v, want %s", c.at, c.zone, s, err, c.want)
		}
	}
}

func TestEndTimeOfADateIsTheEndOfTheDay(t *testing.T) {
	berlin := zone(t, "Europe/Berlin")
	for in, want := range map[string]string{
		"2031-07-01":       "2031-07-01T21:59:00Z",
		"2031-10-26":       "2031-10-26T22:59:00Z",
		"2031-07-01T09:00": "2031-07-01T07:00:00Z",
	} {
		if got, err := endTime(in, berlin); err != nil || got.Format(time.RFC3339) != want {
			t.Errorf("%s: %v %v, want %s", in, got, err, want)
		}
	}
	if _, err := endTime("soon", berlin); err == nil || !strings.Contains(err.Error(), "endsAt") {
		t.Errorf("soon: %v", err)
	}
}

func TestAskedChecksTheQuestions(t *testing.T) {
	q := func(text string, options ...string) questionArg { return questionArg{Question: text, Options: options} }
	many := q("Which?", "A", " ", "B")
	many.Multiple = true
	one := q("Sure?", "Yes")
	one.Multiple = true
	got, err := askArgs{questionArg: many, Questions: []questionArg{one}}.asked()
	if err != nil || len(got) != 2 {
		t.Fatalf("%+v %v", got, err)
	}
	if o := got[0].Options; got[0].ID != "q1" || !got[0].Multiple || len(o) != 2 || o[1] != (domain.ApprovalOption{ID: "option_2", Name: "B", Kind: "answer"}) {
		t.Errorf("the first: %+v", got[0])
	}
	if got[1].ID != "q2" || got[1].Multiple {
		t.Errorf("one option cannot be several: %+v", got[1])
	}
	for name, a := range map[string]askArgs{
		"nothing":          {},
		"an empty one":     {Questions: []questionArg{q("a"), q(" ")}},
		"too many":         {questionArg: q("a"), Questions: slices.Repeat([]questionArg{q("b")}, maxQuestions)},
		"too many options": {questionArg: q("a", slices.Repeat([]string{"x"}, maxOptions+1)...)},
	} {
		if got, err := a.asked(); err == nil {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

func TestAValueTypedAfterItChangedIsHidden(t *testing.T) {
	sc := scrubberFor(map[string]string{"PIN": "old-value"}, map[string]string{"PIN": "new-value"})
	if got := sc.String("typed new-value"); strings.Contains(got, "new-value") {
		t.Error(got)
	}
}

func TestParseSince(t *testing.T) {
	loc := time.FixedZone("CET", 3600)
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, loc)
	for in, want := range map[string]time.Time{
		"24h":                  now.Add(-24 * time.Hour),
		"7d":                   now.Add(-7 * 24 * time.Hour),
		" 2W ":                 now.Add(-14 * 24 * time.Hour),
		"2026-12-24":           time.Date(2026, 12, 24, 0, 0, 0, 0, loc),
		"2026-12-24 08:30":     time.Date(2026, 12, 24, 8, 30, 0, 0, loc),
		"2026-12-24T08:30:00Z": time.Date(2026, 12, 24, 8, 30, 0, 0, time.UTC),
	} {
		if got, err := parseSince(in, now, loc); err != nil || !got.Equal(want) {
			t.Errorf("%q: %v %v, want %v", in, got, err, want)
		}
	}
	for _, in := range []string{"", "yesterday", "7", "d", "99999d", "2026-13-01"} {
		if _, err := parseSince(in, now, loc); err == nil {
			t.Errorf("%q was accepted", in)
		}
	}
}

func TestShowingAfterTheEntryWasClearedAway(t *testing.T) {
	c := onComputer{p: &Provider{}, dev: domain.Device{ID: "d1"}, at: engine.CallPlace{Session: domain.ChatSession("b1")}}
	o := outline{app: "Desk", windows: 1, lines: []outlineLine{{"w0", `w0 window "Desk"`}}}
	c.remember("Desk", nil, o)
	e := c.p.seen.apps[c.seenKey("Desk")]
	e.at = e.at.Add(-2 * controlTime)
	c.p.seen.apps[c.seenKey("Desk")] = e
	c.remember("Other", nil, o)
	c.show("Desk", o.lines)
	if n := c.neverShown("Desk", o.lines); n != 1 {
		t.Errorf("%d lines count as never shown", n)
	}
}
