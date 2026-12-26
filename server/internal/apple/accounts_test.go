package apple_test

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"acorn/internal/appevents"
	"acorn/internal/calendars"
	"acorn/internal/calendars/caldavtest"
	"acorn/internal/events"
)

const meeting = `BEGIN:VCALENDAR
VERSION:2.0
BEGIN:VEVENT
UID:one
DTSTART:20260305T100000Z
DTEND:20260305T110000Z
SUMMARY:Review
ATTENDEE;CN=Bo:mailto:bo@example.com
END:VEVENT
END:VCALENDAR
`

// withAccount gives the bot a calendar account, and the Mac two events: one
// that is in the account too, and one of its own.
func withAccount(t *testing.T, kinds ...string) (*world, *caldavtest.Server) {
	w := newWorld(t, "Europe/Berlin", kinds...)
	srv := caldavtest.New(t)
	srv.Put("Work", "one.ics", meeting)
	acc := calendars.New(calendars.Deps{Store: w.st, Bus: events.NewBus(16)})
	user, pw, provider, name := "ada", caldavtest.Password, "other", "Fastmail"
	if _, err := acc.Set(w.ctx, "", calendars.Input{Provider: &provider, Server: &srv.URL, User: &user, Password: &pw, Name: &name, BotIDs: &[]string{w.bot.ID}}); err != nil {
		t.Fatal(err)
	}
	w.s.Accounts = acc
	w.b.answer = func(_, action string, p map[string]any) (any, error) {
		switch action {
		case "apple_calendar_events":
			return map[string]any{"items": []any{
				map[string]any{"id": "m1", "title": "Review", "start": "2026-03-05T10:00:00Z", "end": "2026-03-05T11:00:00Z", "calendar": "Work"},
				map[string]any{"id": "m2", "title": "Dentist", "start": "2026-03-05T08:00:00Z", "end": "2026-03-05T09:00:00Z", "calendar": "Family"}}}, nil
		case "apple_calendar_list":
			return map[string]any{"items": []any{map[string]any{"name": "Family", "default": true}}}, nil
		case "apple_calendar_event_create":
			return map[string]any{"id": "m3", "title": p["title"], "start": p["start"], "end": p["end"], "calendar": "Family"}, nil
		}
		t.Errorf("unexpected %s", action)
		return nil, nil
	}
	return w, srv
}

func rows(t *testing.T, text string) (titles, ids []string) {
	t.Helper()
	if i := strings.Index(text, "{\"device\""); i > 0 { // inside an outside-data block
		text = text[i : strings.LastIndex(text, "}")+1]
	}
	var out struct{ Events []struct{ ID, Title string } }
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		t.Fatalf("%v: %s", err, text)
	}
	for _, e := range out.Events {
		titles, ids = append(titles, e.Title), append(ids, e.ID)
	}
	return
}

func TestCalendarFromTwoPlaces(t *testing.T) {
	w, srv := withAccount(t, "calendar")
	span := map[string]any{"from": "2026-03-05", "to": "2026-03-05"}
	titles, ids := rows(t, w.want("calendar_events", span, false, "Fastmail, MacBook"))
	if !slices.Equal(titles, []string{"Dentist", "Review"}) {
		t.Fatalf("an event that is in both is there once: %v", titles)
	}
	// Its id leads to the account, the other one to the Mac.
	w.want("calendar_event_read", map[string]any{"id": ids[1]}, false, "bo@example.com")

	// Pages.
	first := w.want("calendar_events", map[string]any{"from": "2026-03-05", "to": "2026-03-05", "limit": 1}, false, `"next": "all.1"`)
	if titles, _ = rows(t, first); !slices.Equal(titles, []string{"Dentist"}) {
		t.Fatal(titles)
	}
	second := w.want("calendar_events", map[string]any{"from": "2026-03-05", "to": "2026-03-05", "limit": 1, "cursor": "all.1"}, false, "Review")
	if strings.Contains(second, `"next"`) {
		t.Fatal(second)
	}
	w.want("calendar_free", map[string]any{"from": "2026-03-05", "to": "2026-03-05"}, false, `"start":"2026-03-05T10:00"`, `"events": 2`, `"start":"2026-03-05T12:00"`)
	w.want("calendar_list", map[string]any{}, false, `"name":"Family"`, `"device":"MacBook"`, `"name":"Holidays"`, `"device":"Fastmail"`)

	// No Mac and no iPhone: the account still answers and the result says so.
	w.b.online = map[string]bool{}
	titles, ids = rows(t, w.want("calendar_events", span, false, "notRead", "Mac or iPhone"))
	if !slices.Equal(titles, []string{"Review"}) {
		t.Fatal(titles)
	}
	w.want("calendar_event_create", map[string]any{"title": "Call", "start": "2026-03-06T09:00"}, false, "Added", `"calendar":"Home"`)
	if c := w.a.reqs[len(w.a.reqs)-1]; !strings.Contains(c.Preview, "Account: Fastmail") {
		t.Fatal(c.Preview)
	}
	// The event changes while the card waits.
	w.a.before = func() { srv.Put("Work", "one.ics", strings.Replace(meeting, "Review", "Review 2", 1)) }
	w.want("calendar_event_update", map[string]any{"id": ids[0], "start": "2026-03-05T15:00"}, true, "changed in the meantime")
	if c := w.a.reqs[len(w.a.reqs)-1]; !strings.Contains(c.Preview, "1 person is invited") {
		t.Fatal(c.Preview)
	}
	w.a.before = nil
	w.want("calendar_event_update", map[string]any{"id": ids[0], "start": "2026-03-05T15:00"}, false, "2026-03-05T16:00")
	w.want("calendar_event_delete", map[string]any{"id": ids[0]}, false, "Deleted")
	if n := len(srv.Objects("Work")); n != 0 {
		t.Fatal(n)
	}

	// The account is down too.
	srv.Down(true)
	w.want("calendar_events", span, true, "does not work now")
}

func TestCalendarGoesWhereItsNameIs(t *testing.T) {
	w, srv := withAccount(t, "calendar")
	at := "2026-03-06T09:00"
	w.want("calendar_event_create", map[string]any{"title": "A", "start": at, "calendar": "work"}, false, `"calendar":"Work"`)
	w.want("calendar_event_create", map[string]any{"title": "B", "start": at, "calendar": "Family"}, false, `"calendar":"Family"`)
	w.want("calendar_event_create", map[string]any{"title": "C", "start": at}, false, `"calendar":"Family"`)
	w.want("calendar_event_create", map[string]any{"title": "D", "start": at, "calendar": "Holidays"}, true, "Family, Home, Work")
	// The account may be the place that has it, so its silence is told. Its
	// list of calendars is asked for again after a while.
	w.s.Accounts.(*calendars.Service).Now = func() time.Time { return time.Now().Add(time.Hour) }
	srv.Down(true)
	w.want("calendar_event_create", map[string]any{"title": "E", "start": at, "calendar": "Work"}, true, "These can: Family.", "does not answer now: Fastmail")
	srv.Down(false)
	if n := len(srv.Objects("Work")); n != 2 {
		t.Fatal(n)
	}
}

// Only the account was given to the bot: it reads nothing from the Mac.
func TestAccountWithoutAppleData(t *testing.T) {
	w, _ := withAccount(t)
	if !slices.Contains(w.names(), "calendar_events") || !w.s.MayReadCalendar(w.ctx, w.bot.ID) {
		t.Fatal(w.names())
	}
	w.want("calendar_events", map[string]any{"from": "2026-03-05", "to": "2026-03-05"}, false, "Review")
	w.want("calendar_events", map[string]any{"from": "2026-03-05", "to": "2026-03-05", "device": "MacBook"}, true, "no device named")
	w.want("apple_data_status", map[string]any{}, false, `{"data":"calendar","state":"ready","device":"Fastmail"}`)
	if len(w.b.calls) != 0 {
		t.Fatal(w.b.calls)
	}
	if !strings.Contains(w.s.Prompt(w.ctx, w.bot.ID), "Fastmail") || !strings.Contains(w.s.SessionKey(w.ctx, w.bot.ID), "Fastmail") {
		t.Fatal("the bot is not told")
	}
	// Triggers and the calls of the calendar.
	places, err := w.s.Appointments(w.ctx, w.bot.ID, time.Date(2026, 3, 8, 0, 0, 0, 0, time.UTC))
	if err != nil || len(places) != 1 || len(places[0].Dates) != 1 || !strings.HasPrefix(places[0].Place, "caldav:") {
		t.Fatal(places, err)
	}
	accounts, err := w.s.Accounts.ForBot(w.ctx, "")
	if err != nil || len(accounts) != 1 {
		t.Fatal(accounts, err)
	}
	if list, err := w.s.AccountAppointments(w.ctx, accounts[0].ID, time.Date(2026, 3, 8, 0, 0, 0, 0, time.UTC)); err != nil || len(list) != 1 {
		t.Fatal(list, err)
	}
	// Another bot has nothing.
	if w.s.MayReadCalendar(w.ctx, "other") {
		t.Fatal("given to a bot nobody chose")
	}
}

// weekly is a series of an hour on Thursdays.
func weekly(title string) string {
	return strings.NewReplacer("UID:one", "UID:"+title, "Review", title, "END:VEVENT", "RRULE:FREQ=WEEKLY\nEND:VEVENT").Replace(meeting)
}

// A trigger remembers each place by itself. So it tells a new series once, and
// a change in the account also while the Mac sleeps for the first time.
func TestTriggersOnTwoPlaces(t *testing.T) {
	w, srv := withAccount(t, "calendar")
	srv.Put("Work", "weekly.ics", weekly("Standup"))
	var memory appevents.CalendarMemory
	now := time.Date(2026, 3, 4, 9, 0, 0, 0, time.UTC)
	check := func(want ...string) {
		t.Helper()
		until := now.Add(appevents.CalendarWindow)
		places, err := w.s.Appointments(w.ctx, w.bot.ID, until)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, p := range places {
			for _, e := range memory.Take(p.Place, p.Dates, now, until, 0) {
				got = append(got, strings.TrimPrefix(e.Name, "event.")+" "+e.Title)
			}
		}
		if !slices.Equal(got, want) {
			t.Fatalf("got %q, want %q", got, want)
		}
	}
	check()
	srv.Put("Work", "new.ics", weekly("Yoga"))
	check("created Yoga")
	srv.Put("Work", "new.ics", strings.Replace(weekly("Yoga"), "END:VEVENT", "LOCATION:Gym\nEND:VEVENT", 1))
	w.b.online = map[string]bool{}
	check("changed Yoga")
	// Another time makes other dates, but not another series.
	srv.Put("Work", "new.ics", strings.ReplaceAll(weekly("Yoga"), "T10", "T09"))
	check()
	// The Mac is back, with an event that the account has too.
	w.b.online = map[string]bool{"mac": true}
	check()
	places, err := w.s.Appointments(w.ctx, w.bot.ID, now.Add(appevents.CalendarWindow))
	if err != nil || len(places) != 2 {
		t.Fatal(places, err)
	}
	for _, a := range places[1].Dates {
		if a.Twin != (a.Title == "Review") {
			t.Fatalf("%s: twin %v", a.Title, a.Twin)
		}
	}
	srv.Put("Work", "one.ics", strings.Replace(meeting, "SUMMARY:Review", "SUMMARY:Review\nLOCATION:Room 1", 1))
	check("changed Review")
	// The account is silent: what the Mac has of it is not new.
	srv.Down(true)
	check()
}

// An account gives a whole range at once, and the pages for the bot are cut
// here.
func TestPagesOfOneAccount(t *testing.T) {
	w, srv := withAccount(t, "calendar")
	srv.Put("Work", "weekly.ics", weekly("Standup"))
	p := map[string]any{"from": "2026-03-01", "to": "2026-05-01", "device": "Fastmail", "limit": 4}
	var got []string
	for range 5 {
		text := w.want("calendar_events", p, false)
		titles, _ := rows(t, text)
		got = append(got, titles...)
		_, rest, more := strings.Cut(text, `"next": "`)
		if !more {
			break
		}
		p["cursor"], _, _ = strings.Cut(rest, `"`)
	}
	if len(got) != 10 {
		t.Fatalf("%d events: %v", len(got), got)
	}
	if n := srv.Count("REPORT"); n != 3*3 {
		t.Errorf("%d downloads for 3 pages of 3 calendars", n)
	}
	w.want("calendar_events", map[string]any{"device": "Fastmail", "cursor": "all.x"}, true, "cursor is not valid")
}

func TestWhatAnAccountLeftOutIsTold(t *testing.T) {
	w, srv := withAccount(t, "calendar")
	srv.Put("Home", "broken.ics", "<p>")
	day := map[string]any{"from": "2026-03-05", "to": "2026-03-05"}
	w.want("calendar_events", day, false, "notRead", "cannot be read: 1", "Review")
	w.want("calendar_free", day, false, "notRead", "cannot be read: 1")
}

// Both parts of the guide can be there, and the rules for them once.
func TestTheGuideSaysItsRulesOnce(t *testing.T) {
	w, _ := withAccount(t, "calendar")
	if guide := w.s.Prompt(w.ctx, w.bot.ID); !strings.Contains(guide, "Calendar accounts") || !strings.Contains(guide, "Apple data") || strings.Count(guide, "<outside-data>") != 1 {
		t.Error(guide)
	}
	w, _ = withAccount(t)
	if guide := w.s.Prompt(w.ctx, w.bot.ID); strings.Count(guide, "<outside-data>") != 1 {
		t.Error(guide)
	}
}
