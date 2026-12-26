package meetings

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"acorn/internal/appevents"
	"acorn/internal/features"
	"acorn/internal/ownserver"
)

func (r *rig) date(id, title string, in time.Duration, people ...string) appevents.Appointment {
	at := time.Now().Add(in).Truncate(time.Second)
	return appevents.Appointment{ID: id, Title: title, Start: at, End: at.Add(30 * time.Minute), Notes: "Join " + meet, People: people, Calendar: "Work"}
}

func (r *rig) upcoming() []map[string]any {
	var out []map[string]any
	for _, e := range r.call("GET", "/api/meetings/upcoming", nil, 200)["events"].([]any) {
		out = append(out, e.(map[string]any))
	}
	return out
}

func TestTheCalendar(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	ctx := context.Background()
	set := func(d ...appevents.Appointment) { r.mu.Lock(); r.dates = d; r.mu.Unlock() }
	other := appevents.Appointment{ID: "x", Title: "Dentist", Start: time.Now(), End: time.Now().Add(time.Hour)}
	set(r.date("a", "Weekly", 2*time.Hour, "Anna", "Me"), other)
	r.s.Refresh(ctx)
	up := r.upcoming()
	if len(up) != 1 || up[0]["title"] != "Weekly" || up[0]["platform"] != "meet" || up[0]["auto"] != false || up[0]["canJoin"] != true {
		t.Fatal(up)
	}
	ev := up[0]["id"].(string)
	r.call("PUT", "/api/meetings/upcoming/"+ev, map[string]any{"plan": "send"}, 200)

	// Another device has other ids, and then the call is moved to now.
	same := r.date("other-device", "Weekly", 2*time.Hour, "Anna", "Me")
	same.Start, _ = time.Parse(time.RFC3339, up[0]["start"].(string))
	set(same)
	r.s.Refresh(ctx)
	if up = r.upcoming(); len(up) != 1 || up[0]["id"] != ev || up[0]["plan"] != "send" {
		t.Fatal(up)
	}
	if r.open() != 0 {
		t.Fatal("too early")
	}
	set(r.date("other-device", "Weekly", 30*time.Second, "Anna", "Me"))
	r.s.Refresh(ctx)
	r.until("a bot goes", func() bool { return len(r.at.sent()) == 1 })
	up = r.upcoming()
	id, _ := up[0]["meetingId"].(string)
	if m := r.meeting(id); m.Title != "Weekly" || m.EventID != ev {
		t.Fatalf("%+v", m)
	}
	r.s.sendDue(ctx)
	r.s.Refresh(ctx)
	if n := r.open(); n != 1 {
		t.Fatal("a second bot:", n)
	}

	// The device is away: the copy stays, with the reason.
	r.mu.Lock()
	r.dateErr = errors.New("The Mac is asleep.")
	r.mu.Unlock()
	r.s.Refresh(ctx)
	got := r.call("GET", "/api/meetings/upcoming", nil, 200)
	if len(got["events"].([]any)) != 1 || got["sources"].([]any)[0].(map[string]any)["problem"] != "The Mac is asleep." {
		t.Fatal(got)
	}
}

// A calendar account is read by the server: a call in it is there once when
// the Mac shows it too, and stays when the Mac sleeps from the start.
func TestCalendarAccounts(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	ctx := context.Background()
	at := r.date("a", "Weekly", 2*time.Hour, "Anna")
	other := at
	other.ID = "b"
	r.mu.Lock()
	r.dates, r.accounts = []appevents.Appointment{at}, map[string][]appevents.Appointment{"acc": {other}}
	r.mu.Unlock()
	r.s.Refresh(ctx)
	if up := r.upcoming(); len(up) != 1 {
		t.Fatal(up)
	}
	r.mu.Lock()
	r.dates, r.dateErr = nil, errors.New("The Mac is asleep.")
	r.accounts["acc"][0].Title = "Weekly 2"
	r.mu.Unlock()
	r.s.Refresh(ctx)
	got := r.call("GET", "/api/meetings/upcoming", nil, 200)
	src := got["sources"].([]any)[1].(map[string]any)
	if up := r.upcoming(); len(up) != 1 || src["kind"] != "account" || src["name"] != "Fastmail" || src["readAt"] == nil {
		t.Fatal(got)
	}
	// The account goes, and with it what only it had.
	r.mu.Lock()
	r.accounts, r.dateErr = nil, nil
	r.mu.Unlock()
	r.s.Refresh(ctx)
	if up := r.upcoming(); len(up) != 0 {
		t.Fatal(up)
	}
}

// Accounts that cannot be listed are not accounts that are gone: their calls
// stay, with what the user chose for them.
func TestAccountsThatCannotBeListedKeepTheirCalls(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	ctx := context.Background()
	r.mu.Lock()
	r.accounts = map[string][]appevents.Appointment{"acc": {r.date("a", "Weekly", 2*time.Hour, "Anna")}}
	r.mu.Unlock()
	r.s.Refresh(ctx)
	id := r.upcoming()[0]["id"].(string)
	if _, err := r.s.Plan(ctx, id, PlanSkip, ""); err != nil {
		t.Fatal(err)
	}
	fail := func(err error) {
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.accountsErr = err; err != nil {
			r.accounts = nil
		}
	}
	fail(errors.New("the store is busy"))
	r.s.Refresh(ctx)
	fail(nil)
	if up := r.upcoming(); len(up) != 1 || up[0]["id"] != id || up[0]["plan"] != PlanSkip {
		t.Fatal(up)
	}
}

func TestTheSwitchThatJoinsByItself(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	ctx := context.Background()
	no := r.date("d", "Declined", 20*time.Second, "Anna", "Ben")
	no.MyAnswer, no.Notes = "declined", "https://meet.google.com/ddd-dddd-ddd"
	alone := r.date("e", "Focus", 20*time.Second)
	alone.Notes = "https://meet.google.com/eee-eeee-eee"
	late := r.date("f", "Runs already", -10*time.Minute, "Anna", "Ben")
	late.Notes = "https://meet.google.com/fff-ffff-fff"
	yes := r.date("g", "Team", 20*time.Second, "Anna", "Ben")
	skip := r.date("h", "Skipped", 20*time.Second, "Anna", "Ben")
	skip.Notes = "https://meet.google.com/hhh-hhhh-hhh"
	r.mu.Lock()
	r.dates = []appevents.Appointment{no, alone, late, yes, skip}
	r.mu.Unlock()
	r.s.Refresh(ctx)
	for _, e := range r.upcoming() {
		if e["title"] == "Skipped" {
			r.call("PUT", "/api/meetings/upcoming/"+e["id"].(string), map[string]any{"plan": "skip"}, 200)
		}
	}
	if r.open() != 0 {
		t.Fatal("the switch is off")
	}
	r.call("PATCH", "/api/meetings/settings", map[string]any{"autoJoin": true}, 200)
	r.s.sendDue(ctx)
	r.until("a bot", func() bool { return len(r.at.sent()) == 1 })
	if sent := r.at.sent(); r.open() != 1 || sent[0]["meeting_url"] != meet {
		t.Fatal(r.open(), sent)
	}
}

func TestMeetingsTurnedOff(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	ctx := context.Background()
	r.call("PATCH", "/api/meetings/settings", map[string]any{"autoJoin": true}, 200)
	if _, err := features.Set(ctx, r.s.Store, r.s.Bus, map[string]bool{features.Meetings: false}, nil); err != nil {
		t.Fatal(err)
	}
	r.mu.Lock()
	r.dates = []appevents.Appointment{r.date("g", "Team", 20*time.Second, "Anna", "Ben")}
	r.mu.Unlock()
	r.s.Refresh(ctx)
	r.s.sendDue(ctx)
	if r.open() != 0 {
		t.Fatal("a bot went")
	}
	if r.s.Prompt(ctx, "") != "" {
		t.Fatal("the prompt still has it")
	}
}

func TestAFeed(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	at := time.Now().Add(3 * time.Hour).UTC()
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, "BEGIN:VCALENDAR\r\nX-WR-CALNAME:Team\r\nBEGIN:VEVENT\r\nUID:1\r\nSUMMARY:Review\r\nDTSTART:%s\r\nDURATION:PT1H\r\nLOCATION:%s\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n", at.Format("20060102T150405Z"), meet)
	}))
	defer web.Close()
	set := r.call("POST", "/api/meetings/feeds", map[string]any{"url": web.URL + "/secret.ics"}, 200)
	feeds := set["feeds"].([]any)
	if len(feeds) != 1 || feeds[0].(map[string]any)["name"] != "Team" || strings.Contains(fmt.Sprint(set), "secret.ics") {
		t.Fatal(set)
	}
	if up := r.upcoming(); len(up) != 1 || up[0]["calendar"] != "Team" {
		t.Fatal(up)
	}
	r.call("POST", "/api/meetings/feeds", map[string]any{"url": r.at.URL}, 400)
	r.call("DELETE", "/api/meetings/feeds/"+feeds[0].(map[string]any)["id"].(string), nil, 200)
	if up := r.upcoming(); len(up) != 0 {
		t.Fatal(up)
	}
}

func TestAnAddressThatDoesNotAnswerIsSaidPlainly(t *testing.T) {
	t.Parallel()
	_, _, err := readFeed(context.Background(), "http://127.0.0.1:1/s3cr3t.ics", time.Now(), time.Now(), time.UTC)
	if err == nil || strings.Contains(err.Error(), "s3cr3t") || strings.Contains(err.Error(), "dial") {
		t.Fatal(err)
	}
}

// An address, or one it leads to, may name the metadata service of a cloud.
func TestAFeedReadsNothingOfTheHost(t *testing.T) {
	t.Parallel()
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://169.254.169.254/latest/", http.StatusFound)
	}))
	defer web.Close()
	for _, address := range []string{"http://169.254.169.254/latest/", web.URL} {
		if _, _, err := readFeed(context.Background(), address, time.Now(), time.Now(), time.UTC); err == nil || err.Error() != ownserver.ErrBlocked.Error() {
			t.Errorf("%s: %v", address, err)
		}
	}
}

func TestTheCopyOfTheCalendar(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 5, 4, 9, 0, 0, 0, time.UTC)
	at := func(h int, source string) call {
		return call{Sources: []string{source}, Title: "x", URL: meet, Start: now.Add(time.Duration(h) * time.Hour), End: now.Add(time.Duration(h+1) * time.Hour)}
	}
	chosen := func(c call, id string, ch choice) call { c.ID, c.choice = id, ch; return c }
	send := choice{Plan: PlanSend, MeetingID: "m1"}
	states := map[string]sourceState{"device": {Name: "Mac"}, "f": {Name: "Team"}}
	for name, c := range map[string]struct {
		old   []call
		reads []reading
		want  func(calls []call, states map[string]sourceState) bool
	}{
		"a calendar that could not be read stays": {
			[]call{chosen(at(2, "f|1"), "a", send)}, []reading{{source: "device"}, {source: "f", err: errors.New("away")}},
			func(c []call, st map[string]sourceState) bool {
				return len(c) == 1 && c[0].ID == "a" && c[0].choice == send && st["f"].Problem == "away" && st["f"].Name == "Team" && st["device"].ReadAt != nil
			}},
		"a date that is gone goes": {
			[]call{chosen(at(2, "f|1"), "a", choice{Plan: PlanSend})}, []reading{{source: "device"}, {source: "f"}},
			func(c []call, _ map[string]sourceState) bool { return len(c) == 0 }},
		"a calendar that was removed takes its dates along": {
			[]call{at(2, "f|1")}, []reading{{source: "device"}},
			func(c []call, st map[string]sourceState) bool { return len(c) == 0 && len(st) == 1 }},
		"a call that has begun stays while its bot is there": {
			[]call{chosen(at(-1, "f|1"), "a", send)}, []reading{{source: "f"}},
			func(c []call, _ map[string]sourceState) bool {
				return len(c) == 1 && c[0].ID == "a" && len(c[0].Sources) == 0
			}},
		"a call that has begun stays when its bot could not be sent": {
			[]call{chosen(at(-1, "f|1"), "a", choice{Tried: true})}, []reading{{source: "f"}},
			func(c []call, _ map[string]sourceState) bool { return len(c) == 1 && c[0].ID == "a" && c[0].Tried }},
		"the same call in two calendars is one": {
			nil, []reading{{source: "device", calls: []call{at(2, "device|9")}}, {source: "f", calls: []call{at(2, "f|1")}}},
			func(c []call, _ map[string]sourceState) bool {
				return len(c) == 1 && len(c[0].Sources) == 2 && c[0].ID != ""
			}},
		"put off, it gets a new try": {
			[]call{chosen(at(1, "f|1"), "a", choice{Plan: PlanSend, Tried: true})}, []reading{{source: "f", calls: []call{at(3, "f|1")}}},
			func(c []call, _ map[string]sourceState) bool {
				return len(c) == 1 && c[0].ID == "a" && !c[0].Tried && c[0].Plan == PlanSend
			}},
	} {
		got := mergeCalendar(calendarCopy{Calls: c.old, States: states}, c.reads, now)
		if !c.want(got.Calls, got.States) {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

// One failed try is told once, and the user can ask for another.
func TestABotThatCouldNotBeSentIsNotSentAgain(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.stop() // its own look at the calendar would come in between
	ctx := context.Background()
	d := r.date("z", "Zoom", 20*time.Second, "Anna", "Ben")
	d.Notes = "https://us02web.zoom.us/j/123456" // without keys
	r.mu.Lock()
	r.dates = []appevents.Appointment{d}
	r.mu.Unlock()
	r.call("PATCH", "/api/meetings/settings", map[string]any{"autoJoin": true}, 200)
	r.s.Refresh(ctx)
	r.s.sendDue(ctx)
	r.mu.Lock()
	news := slices.Clone(r.inbox)
	r.mu.Unlock()
	if len(news) != 1 || !strings.Contains(news[0], "Could not join: Zoom") {
		t.Fatal(news)
	}
	if up := r.upcoming(); len(up) != 1 || up[0]["meetingId"] != nil {
		t.Fatal(up)
	}
}

func TestACallNamesNoMeetingThatCouldNotBeStored(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.stop() // its own look at the calendar would come in between
	ctx := context.Background()
	r.mu.Lock()
	r.dates = []appevents.Appointment{r.date("a", "Team", 20*time.Second, "Anna", "Ben")}
	r.mu.Unlock()
	r.call("PATCH", "/api/meetings/settings", map[string]any{"autoJoin": true}, 200)
	heal := r.failWrites()
	r.s.Refresh(ctx)
	heal()
	if up := r.upcoming(); r.open() != 0 || len(up) != 1 || up[0]["meetingId"] != nil {
		t.Fatal(r.open(), up)
	}
}

// Version 0.3.0 wrote "-" for a bot that could not be sent.
func TestAFailedTryOfAnOlderVersion(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.stop() // a reading of the calendars would replace the copy
	ctx := context.Background()
	if err := r.st.SetSetting(ctx, keyUpcoming, `{"calls":[{"id":"a","plan":"send","meetingId":"-"}]}`); err != nil {
		t.Fatal(err)
	}
	if c, err := r.s.callByID(ctx, "a"); err != nil || !c.Tried || c.MeetingID != "" || c.Plan != PlanSend {
		t.Fatalf("%+v %v", c, err)
	}
}
