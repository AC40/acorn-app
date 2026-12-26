package calendars_test

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"acorn/internal/apple"
	"acorn/internal/calendars"
	"acorn/internal/calendars/caldavtest"
	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/httpx"
	"acorn/internal/store"
	"acorn/internal/store/storetest"
	"acorn/internal/usertz"
)

type world struct {
	t   *testing.T
	ctx context.Context
	st  *store.Store
	bus *events.Bus
	s   *calendars.Service
	id  string
	now time.Time
}

func ptr[T any](v T) *T { return &v }

func newWorld(t *testing.T) *world {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(ctx, storetest.File(t, t.TempDir()+"/a.db"), store.NewDevSealer())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if err := usertz.Set(ctx, st, "Europe/Berlin"); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 3, 4, 9, 0, 0, 0, time.UTC)
	if err := st.CreateBot(ctx, domain.Bot{ID: "bot1", Handle: "pip", Name: "Pip", ThreadID: "t1", CreatedAt: now, UpdatedAt: now, LastActivityAt: now}); err != nil {
		t.Fatal(err)
	}
	w := &world{t: t, ctx: ctx, st: st, bus: events.NewBus(16), now: now}
	w.s = calendars.New(calendars.Deps{Store: st, Bus: w.bus, Now: func() time.Time { return w.now }})
	return w
}

func input(server, user, password string) calendars.Input {
	return calendars.Input{Provider: ptr("other"), Server: &server, User: &user, Password: &password}
}

func (w *world) connect(server string) calendars.Account {
	w.t.Helper()
	in := input(server, caldavtest.User, caldavtest.Password)
	in.Name, in.BotIDs = ptr("Mine"), &[]string{"bot1"}
	a, err := w.s.Set(w.ctx, "", in)
	if err != nil {
		w.t.Fatal(err)
	}
	w.id = a.ID
	return a
}

func (w *world) overview() []calendars.Account {
	w.t.Helper()
	ov, err := w.s.Overview(w.ctx)
	if err != nil {
		w.t.Fatal(err)
	}
	return ov.Accounts
}

func (w *world) state() calendars.State { w.t.Helper(); return w.overview()[0].Status.State }

// mayUse are the accounts of a bot.
func (w *world) mayUse(bot string) int {
	w.t.Helper()
	l, err := w.s.ForBot(w.ctx, bot)
	if err != nil {
		w.t.Fatal(err)
	}
	return len(l)
}

// says checks that an error is one for the model, with a text in it.
func (w *world) says(err error, part string) apple.Error {
	w.t.Helper()
	e, ok := errors.AsType[apple.Error](err)
	if !ok || !strings.Contains(e.Error(), part) {
		w.t.Fatalf("%v, want %q", err, part)
	}
	return e
}

func at(s string) time.Time {
	t, err := time.Parse("2006-01-02T15:04", s)
	if err != nil {
		panic(err)
	}
	return t
}

func days(from, to string) apple.EventQuery {
	return apple.EventQuery{From: at(from + "T00:00"), To: at(to + "T00:00")}
}

func (w *world) events(from, to string) []apple.Event {
	w.t.Helper()
	l, notRead, err := w.s.Events(w.ctx, w.id, days(from, to))
	if err != nil || len(notRead) != 0 {
		w.t.Fatal(notRead, err)
	}
	return l
}

// timed is a draft with a time, given in UTC.
func timed(title, from, to string) apple.EventDraft {
	return apple.EventDraft{Title: &title, AllDay: ptr(false), Start: ptr(at(from)), End: ptr(at(to))}
}

func allDay(title string, from, to apple.Day) apple.EventDraft {
	return apple.EventDraft{Title: &title, AllDay: ptr(true), FirstDay: from, LastDay: to}
}

// of makes a draft one for an event that was read.
func of(e apple.Event, scope string, p apple.EventDraft) apple.EventDraft {
	p.ID, p.Version, p.Scope = e.ID, e.Version, scope
	return p
}

func (w *world) create(p apple.EventDraft) apple.Event {
	w.t.Helper()
	e, err := w.s.CreateEvent(w.ctx, w.id, p)
	if err != nil {
		w.t.Fatal(err)
	}
	return e
}

func (w *world) update(p apple.EventDraft) apple.Event {
	w.t.Helper()
	e, err := w.s.UpdateEvent(w.ctx, w.id, p)
	if err != nil {
		w.t.Fatal(err)
	}
	return e
}

func (w *world) delete(e apple.Event, scope string) {
	w.t.Helper()
	if err := w.s.DeleteEvent(w.ctx, w.id, of(e, scope, apple.EventDraft{})); err != nil {
		w.t.Fatal(err)
	}
}

// The same way through an account on the server of the tests and, when
// ACORN_CALDAV_URL names one (user "ada", any password), on a real one.
func TestAccount(t *testing.T) {
	urls := map[string]string{"fake": caldavtest.New(t).URL}
	if u := os.Getenv("ACORN_CALDAV_URL"); u != "" {
		urls["real"] = u
	}
	for name, u := range urls {
		t.Run(name, func(t *testing.T) { throughAccount(t, u) })
	}
}

func throughAccount(t *testing.T, server string) {
	w := newWorld(t)
	a := w.connect(server)
	if len(a.Calendars) == 0 || a.Status.State != calendars.StateOK || a.Default == "" {
		t.Fatalf("%+v", a)
	}
	// Berlin changes the clock on 2026-03-29.
	p := timed("Übung; one, two", "2026-03-23T13:00", "2026-03-23T14:00")
	p.Location, p.Notes, p.AlarmMinutes = ptr("Room 1"), ptr("a\nb"), &[]int{10}
	p.Repeat = &apple.Repeat{Every: "week", Interval: 1, Days: []string{"mon"}, Until: "2026-04-20"}
	e := w.create(p)
	if e.Title != "Übung; one, two" || e.ID == "" || e.Repeats != "every week on mon until 2026-04-20" || len(e.AlarmMinutes) != 1 {
		t.Fatalf("created: %+v", e)
	}
	l := w.events("2026-03-01", "2026-05-01")
	if len(l) != 5 || !l[0].Start.Equal(at("2026-03-23T13:00")) || !l[1].Start.Equal(at("2026-03-30T12:00")) {
		t.Fatalf("a series keeps its time on the clock: %+v", l)
	}
	if l[0].Series == "" || l[0].Series != l[4].Series || l[0].ID == l[4].ID {
		t.Fatalf("the dates do not say that they are one series: %+v", l)
	}
	// One date moves, the others stay.
	e = w.update(of(l[1], "this", timed("Moved", "2026-03-31T08:00", "2026-03-31T09:00")))
	if e.Title != "Moved" || !e.Start.Equal(at("2026-03-31T08:00")) {
		t.Fatalf("moved: %+v", e)
	}
	if l = w.events("2026-03-01", "2026-05-01"); len(l) != 5 || l[1].Title != "Moved" || l[2].Title != "Übung; one, two" {
		t.Fatalf("%+v", l)
	}
	// What was read before is old now.
	stale := l[2]
	stale.Version = `"old"`
	w.says(w.s.DeleteEvent(w.ctx, w.id, of(stale, "this", apple.EventDraft{})), "changed in the meantime")
	// This date and all after it.
	w.update(of(l[3], "future", apple.EventDraft{Location: ptr("Room 2")}))
	l = w.events("2026-03-01", "2026-05-01")
	if len(l) != 5 || l[2].Location != "Room 1" || l[3].Location != "Room 2" || l[4].Location != "Room 2" {
		t.Fatalf("future: %+v", l)
	}
	w.delete(l[4], "this")
	w.delete(l[0], "future")
	if l = w.events("2026-03-01", "2026-05-01"); len(l) != 1 || l[0].Location != "Room 2" {
		t.Fatalf("deleted: %+v", l)
	}
	// All days, and the edges of a range.
	e = w.create(allDay("Trip", "2026-06-10", "2026-06-12"))
	if !e.AllDay || e.FirstDay != "2026-06-10" || e.LastDay != "2026-06-12" {
		t.Fatalf("days: %+v", e)
	}
	if n := len(w.events("2026-06-13", "2026-06-20")); n != 0 {
		t.Fatalf("%d after the last day", n)
	}
	e, err := w.s.Event(w.ctx, w.id, e.ID)
	if err != nil {
		t.Fatal(err)
	}
	e = w.update(of(e, "this", apple.EventDraft{Title: ptr("Long trip")}))
	w.delete(e, "this")
	_, err = w.s.Event(w.ctx, w.id, e.ID)
	w.says(err, "not there")
	w.delete(l[0], "future")
	if l = w.events("2026-01-01", "2027-01-01"); len(l) != 0 {
		t.Fatalf("left: %+v", l)
	}
}

const invitation = `BEGIN:VCALENDAR
VERSION:2.0
BEGIN:VEVENT
UID:x
DTSTART:20260305T100000Z
DTEND:20260305T110000Z
SUMMARY:Review
ORGANIZER;CN=Bo:mailto:bo@example.com
ATTENDEE;PARTSTAT=TENTATIVE:mailto:ada@example.com
END:VEVENT
END:VCALENDAR
`

func TestWhatCannotBeChanged(t *testing.T) {
	srv := caldavtest.New(t)
	w := newWorld(t)
	w.connect(srv.URL)
	srv.Put("Work", "x.ics", invitation)
	srv.Put("Holidays", "y.ics", strings.NewReplacer("ORGANIZER;CN=Bo:mailto:bo@example.com\n", "", "ATTENDEE;PARTSTAT=TENTATIVE:mailto:ada@example.com\n", "", "Review", "Day off").Replace(invitation))
	l := w.events("2026-03-05", "2026-03-06")
	if len(l) != 2 {
		t.Fatalf("%+v", l)
	}
	for _, e := range l {
		if !e.ReadOnly || !e.FromOthers || e.Title == "Review" && e.MyAnswer != "maybe" {
			t.Fatalf("%+v", e)
		}
		w.says(w.s.DeleteEvent(w.ctx, w.id, apple.EventDraft{}), "not there")
		w.says(w.s.DeleteEvent(w.ctx, w.id, of(e, "this", apple.EventDraft{})), "does not allow")
	}
	for calendar, part := range map[string]string{"Holidays": "no calendar here that can be changed", "Nope": "Home, Work, Holidays"} {
		p := allDay("x", "2026-03-05", "2026-03-05")
		p.Calendar = calendar
		_, err := w.s.CreateEvent(w.ctx, w.id, p)
		w.says(err, part)
	}
	if srv.Count("PUT")+srv.Count("DELETE") != 0 {
		t.Fatal(srv.Requests)
	}
}

// An id comes through a model. It leads only to a file in a calendar of the
// account, also when a proxy takes the escapes out of an address.
func TestAnIDLeadsOnlyToAFileInACalendar(t *testing.T) {
	srv := caldavtest.New(t)
	w := newWorld(t)
	w.connect(srv.URL)
	for _, p := range []string{"/dav/principals/ada/", caldavtest.Home, caldavtest.Home + "Work/", caldavtest.Home + "Work/../Home/x.ics", caldavtest.Home + "Work/%2e%2e", "/etc/passwd", "//evil.example/dav",
		caldavtest.Home + "Work/..%2f..%2fbob%2fx.ics", caldavtest.Home + "Work/%2e%2e%2Fx.ics", caldavtest.Home + "Work/..%5cx.ics", caldavtest.Home + "Work/x.ics?a=b"} {
		_, err := w.s.Event(w.ctx, w.id, base64.RawURLEncoding.EncodeToString([]byte(p)))
		w.says(err, "not there")
	}
	if n := srv.Count("GET"); n != 0 {
		t.Fatalf("%d requests went out: %v", n, srv.Requests)
	}
}

func TestStateAndPassword(t *testing.T) {
	srv := caldavtest.New(t)
	w := newWorld(t)
	set := func(id string, in calendars.Input) error { _, err := w.s.Set(w.ctx, id, in); return err }
	if err := set("", input(srv.URL, "ada", "wrong")); err == nil || !strings.Contains(err.Error(), "does not accept") {
		t.Fatal(err)
	}
	a := w.connect(srv.URL)
	if err := set("", input(srv.URL, "ada", caldavtest.Password)); err == nil {
		t.Fatal("the same account twice")
	}
	// The password does not go to another server.
	other := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { t.Error("the password went out", r.Header) }))
	defer other.Close()
	if err := set(a.ID, calendars.Input{Server: &other.URL}); err == nil {
		t.Fatal("a new server with the old password")
	}
	raw, err := w.st.Setting(w.ctx, "calendar_account:"+a.ID)
	if err != nil || strings.Contains(raw, caldavtest.Password) || strings.Contains(string(domain.MustJSON(w.overview())), caldavtest.Password) {
		t.Fatal("the password can be read", err)
	}

	read := func() error {
		_, _, err := w.s.Events(w.ctx, w.id, days("2026-03-05", "2026-03-06"))
		return err
	}
	srv.SetPassword("new")
	w.says(read(), "new password")
	if w.state() != calendars.StateSignIn {
		t.Fatal(w.state())
	}
	if err := set(a.ID, calendars.Input{Password: ptr("new")}); err != nil || w.state() != calendars.StateOK {
		t.Fatal(err, w.state())
	}
	srv.Down(true)
	if e := w.says(read(), "does not work now"); !e.Away {
		t.Fatalf("%+v", e)
	}
	if w.state() != calendars.StateUnreachable {
		t.Fatal(w.state())
	}
	srv.Down(false)
	if _, err := w.s.Check(w.ctx, a.ID); err != nil || w.state() != calendars.StateOK {
		t.Fatal(err, w.state())
	}
	if w.mayUse("bot1") != 1 || w.mayUse("bot2") != 0 || w.mayUse("") != 1 {
		t.Fatal("who may use it")
	}
	if err := w.s.Delete(w.ctx, a.ID); err != nil || len(w.overview()) != 0 {
		t.Fatal(err)
	}
	if err := w.s.Delete(w.ctx, a.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatal(err)
	}
	w.says(read(), "no longer connected")
}

func TestRedirectKeepsThePassword(t *testing.T) {
	away := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { t.Error("asked", r.Header) }))
	defer away.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, away.URL+"/dav/", http.StatusFound) }))
	defer srv.Close()
	w := newWorld(t)
	if _, err := w.s.Set(w.ctx, "", input(srv.URL, "ada", "p")); err == nil {
		t.Fatal("followed")
	}
}

func TestWhichCalendarsAreFound(t *testing.T) {
	srv := caldavtest.New(t)
	srv.Share("Team")
	for address, want := range map[string]string{
		srv.URL:                                   "Home Work Holidays(read) Team(shared)",
		srv.URL + "/dav/principals/ada/":          "Home Work Holidays(read) Team(shared)",
		srv.URL + caldavtest.Home + "Work/":       "Work", // the address of one calendar
		srv.URL + caldavtest.Home + "Team/":       "Team(shared)",
		srv.URL + caldavtest.Home + "Tasks/":      "This account has no calendars.",
		srv.URL + "/dav/principals/nobody-there/": "There is no calendar server at this address.",
	} {
		w := newWorld(t)
		a, err := w.s.Set(w.ctx, "", input(address, "ada", caldavtest.Password))
		var got []string
		for _, c := range a.Calendars {
			name := c.Name
			if c.ReadOnly {
				name += "(read)"
			}
			if c.Shared {
				name += "(shared)"
			}
			got = append(got, name)
		}
		if err != nil {
			got = []string{err.Error()}
		}
		if s := strings.Join(got, " "); s != want {
			t.Errorf("%s: %s, want %s", address, s, want)
		}
	}
}

// weekly makes four Mondays and returns them.
func (w *world) weekly() []apple.Event {
	w.t.Helper()
	p := timed("Standup", "2026-03-09T09:00", "2026-03-09T09:15")
	p.Calendar, p.Repeat = "Work", &apple.Repeat{Every: "week", Interval: 1, Count: 4}
	w.create(p)
	return w.events("2026-03-01", "2026-05-01")
}

// A change of "this and all following dates" is two changes on the server.
// Whatever happens between them, no date is lost.
func TestASeriesThatIsCutInTwoLosesNoDate(t *testing.T) {
	type step struct {
		method string // "later" and "old" are the two PUTs
		fault  caldavtest.Fault
	}
	stored, lost := caldavtest.Fault{Status: 504, Done: true}, caldavtest.Fault{Status: 502}
	no, fine := caldavtest.Fault{Status: 403}, caldavtest.Fault{}
	for name, c := range map[string]struct {
		steps   []step // the last one of a kind goes on
		says    string // "" when it works
		objects int
		dates   int
	}{
		"the old part is stored, but the answer is an error": {[]step{{"old", stored}, {"old", fine}}, "", 2, 4},
		"the same, and it always answers so":                 {[]step{{"old", stored}}, "may be there twice", 2, 4},
		"the old part goes through at the second try":        {[]step{{"old", lost}, {"old", fine}}, "", 2, 4},
		"the old part never goes through":                    {[]step{{"old", lost}}, "may be there twice", 2, 6},
		"the server refuses the old part":                    {[]step{{"old", no}}, "does not allow", 1, 4},
		"and the later part cannot be taken back":            {[]step{{"old", no}, {"DELETE", lost}}, "may be there twice", 2, 6},
		"the later part is stored, but the answer is lost":   {[]step{{"later", stored}}, "does not work now", 1, 4},
		"and it cannot be taken back":                        {[]step{{"later", stored}, {"DELETE", lost}}, "not known whether", 2, 6},
		"the later part is refused":                          {[]step{{"later", caldavtest.Fault{Status: 507}}}, "does not work now", 1, 4},
	} {
		t.Run(name, func(t *testing.T) {
			srv := caldavtest.New(t)
			w := newWorld(t)
			w.connect(srv.URL)
			third := w.weekly()[2]
			raw, _ := base64.RawURLEncoding.DecodeString(third.Series)
			seen := map[string]int{}
			srv.On(func(method, path string) caldavtest.Fault {
				if method == "PUT" {
					method = map[bool]string{true: "old", false: "later"}[path == string(raw)]
				}
				var mine []step
				for _, s := range c.steps {
					if s.method == method {
						mine = append(mine, s)
					}
				}
				if len(mine) == 0 {
					return caldavtest.Fault{}
				}
				n := min(seen[method], len(mine)-1)
				seen[method]++
				return mine[n].fault
			})
			_, err := w.s.UpdateEvent(w.ctx, w.id, of(third, "future", apple.EventDraft{Location: ptr("Room 2")}))
			srv.On(nil)
			if c.says == "" && err != nil {
				t.Fatal(err)
			} else if c.says != "" {
				w.says(err, c.says)
			}
			l := w.events("2026-03-01", "2026-05-01")
			if n := len(srv.Objects("Work")); n != c.objects || len(l) != c.dates {
				t.Fatalf("%d objects and %d dates, want %d and %d", n, len(l), c.objects, c.dates)
			}
		})
	}
}

// A date that somebody else changed while the answer was open is not taken for
// Acorn's own change.
func TestASeriesThatSomebodyElseChangedIsNotCut(t *testing.T) {
	srv := caldavtest.New(t)
	w := newWorld(t)
	w.connect(srv.URL)
	l := w.weekly()
	raw, _ := base64.RawURLEncoding.DecodeString(l[0].Series)
	theirs, first := strings.ReplaceAll(srv.Objects("Work")[0], "Standup", "Theirs"), true
	srv.On(func(method, path string) caldavtest.Fault {
		if method != "PUT" || path != string(raw) || !first {
			return caldavtest.Fault{}
		}
		first = false
		srv.Put("Work", path[strings.LastIndex(path, "/")+1:], theirs)
		return caldavtest.Fault{Status: 502}
	})
	_, err := w.s.UpdateEvent(w.ctx, w.id, of(l[2], "future", apple.EventDraft{Location: ptr("Room 2")}))
	w.says(err, "changed in the meantime")
	if l = w.events("2026-03-01", "2026-05-01"); len(l) != 4 || l[3].Title != "Theirs" {
		t.Fatalf("%+v", l)
	}
}

func TestWhatABotIsToldAfterAFailedWrite(t *testing.T) {
	p := timed("Call", "2026-03-09T09:00", "2026-03-09T09:15")
	for name, c := range map[string]struct {
		method string
		status int
		says   string
		state  calendars.State
	}{
		"an error after the change was sent":  {"PUT", 502, "not known whether this was done. Do not send it again", calendars.StateUnreachable},
		"an error before a change was sent":   {"GET", 502, "does not work now", calendars.StateUnreachable},
		"too many requests":                   {"PUT", 429, "does not work now", calendars.StateUnreachable},
		"a server that does not like it":      {"PUT", 415, "did not take the event", calendars.StateOK},
		"an event that is too large for them": {"PUT", 413, "did not take the event", calendars.StateOK},
	} {
		t.Run(name, func(t *testing.T) {
			srv := caldavtest.New(t)
			w := newWorld(t)
			w.connect(srv.URL)
			e := w.create(p)
			srv.On(func(method, _ string) caldavtest.Fault {
				if method == c.method {
					return caldavtest.Fault{Status: c.status}
				}
				return caldavtest.Fault{}
			})
			_, err := w.s.UpdateEvent(w.ctx, w.id, of(e, "this", apple.EventDraft{Title: ptr("New")}))
			w.says(err, c.says)
			if w.state() != c.state {
				t.Fatal(w.state())
			}
		})
	}
	t.Run("the server is gone", func(t *testing.T) {
		srv := caldavtest.New(t)
		// Without a connection from before: on one of those the write may be
		// sent before the end is seen, and then its outcome is open.
		srv.Config.SetKeepAlivesEnabled(false)
		w := newWorld(t)
		w.connect(srv.URL)
		srv.Close()
		_, err := w.s.CreateEvent(w.ctx, w.id, p)
		w.says(err, "does not work now") // the request never went out
	})
}

func TestADateThatIsNotThereSaysNothingAboutTheServer(t *testing.T) {
	srv := caldavtest.New(t)
	w := newWorld(t)
	w.connect(srv.URL)
	l := w.weekly()
	w.delete(l[1], "this")
	_, err := w.s.Event(w.ctx, w.id, l[1].ID)
	w.says(err, "not there")
	if w.state() != calendars.StateOK {
		t.Fatal(w.overview()[0].Status)
	}
}

func TestEventsNameWhatIsMissing(t *testing.T) {
	srv := caldavtest.New(t)
	w := newWorld(t)
	w.connect(srv.URL)
	w.weekly()
	srv.Put("Home", "broken.ics", "<p>no calendar</p>")
	srv.On(func(method, path string) caldavtest.Fault {
		if path == caldavtest.Home+"Holidays/" {
			return caldavtest.Fault{Status: 403}
		}
		return caldavtest.Fault{}
	})
	l, notRead, err := w.s.Events(w.ctx, w.id, days("2026-03-01", "2026-05-01"))
	if err != nil || len(l) != 4 || len(notRead) != 2 || !strings.Contains(notRead[0], "Mine, calendar Home: events that cannot be read: 1") || !strings.Contains(notRead[1], "Holidays") {
		t.Fatal(len(l), notRead, err)
	}
}

// hold makes the next request with a method wait. arrived is closed when it
// came, release lets it go on.
func hold(t *testing.T, srv *caldavtest.Server, method string) (arrived chan struct{}, release func()) {
	arrived, gate := make(chan struct{}), make(chan struct{})
	var once atomic.Bool
	srv.On(func(m, _ string) caldavtest.Fault {
		if m == method && once.CompareAndSwap(false, true) {
			close(arrived)
			<-gate
		}
		return caldavtest.Fault{}
	})
	var open atomic.Bool
	release = func() {
		if open.CompareAndSwap(false, true) {
			close(gate)
		}
	}
	t.Cleanup(release)
	return arrived, release
}

// The server takes its time for a new password. What the user changes
// meanwhile stays, above all which bots may read.
func TestAChangeKeepsWhatWasSavedWhileTheServerWasAsked(t *testing.T) {
	srv := caldavtest.New(t)
	w := newWorld(t)
	a := w.connect(srv.URL)
	srv.SetPassword("new")
	arrived, release := hold(t, srv, "PROPFIND")
	done := make(chan error)
	go func() {
		_, err := w.s.Set(w.ctx, a.ID, calendars.Input{Password: ptr("new")})
		done <- err
	}()
	<-arrived
	if _, err := w.s.Set(w.ctx, a.ID, calendars.Input{BotIDs: &[]string{}, Name: ptr("Ours")}); err != nil {
		t.Fatal(err)
	}
	release()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if w.mayUse("bot1") != 0 {
		t.Error("the bot has its access back")
	}
	if got := w.overview()[0]; got.Name != "Ours" {
		t.Error(got.Name)
	}
	if l := w.events("2026-03-01", "2026-05-01"); len(l) != 0 {
		t.Error("the new password is not used", l)
	}
}

func TestTheSameAccountAddedTwiceAtOnceIsThereOnce(t *testing.T) {
	srv := caldavtest.New(t)
	w := newWorld(t)
	arrived, release := hold(t, srv, "PROPFIND")
	done := make(chan error)
	go func() {
		_, err := w.s.Set(w.ctx, "", input(srv.URL, "ada", caldavtest.Password))
		done <- err
	}()
	<-arrived
	w.connect(srv.URL)
	release()
	if e, ok := errors.AsType[*httpx.Error](<-done); !ok || e.Code != "exists" {
		t.Error(e)
	}
	if n := len(w.overview()); n != 1 {
		t.Fatalf("%d accounts", n)
	}
}

// What the old server said does not go into an account that has a new one.
func TestCalendarsOfTheOldSignInAreNotKept(t *testing.T) {
	old, next := caldavtest.New(t), caldavtest.New(t)
	next.Share("Team")
	w := newWorld(t)
	a := w.connect(old.URL)
	arrived, release := hold(t, old, "PROPFIND")
	done := make(chan error)
	go func() { _, err := w.s.Check(w.ctx, a.ID); done <- err }()
	<-arrived
	if _, err := w.s.Set(w.ctx, a.ID, calendars.Input{Server: &next.URL, Password: ptr(caldavtest.Password)}); err != nil {
		t.Fatal(err)
	}
	release()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if got := w.overview()[0]; len(got.Calendars) != 4 || !strings.HasPrefix(got.Calendars[0].URL, next.URL) {
		t.Fatalf("%+v", got)
	}
}

func TestTheListOfCalendarsIsReadAgainAfterTenMinutes(t *testing.T) {
	srv := caldavtest.New(t)
	w := newWorld(t)
	w.connect(srv.URL)
	before := srv.Count("PROPFIND")
	w.now = w.now.Add(9 * time.Minute)
	w.events("2026-03-01", "2026-03-02")
	if srv.Count("PROPFIND") != before {
		t.Fatal("asked again too early")
	}
	srv.Share("Team")
	w.now = w.now.Add(time.Minute)
	w.events("2026-03-01", "2026-03-02")
	if l := w.overview()[0].Calendars; len(l) != 4 {
		t.Fatalf("%+v", l)
	}
}

// After a restore with another key the password cannot be read. The account
// does not vanish: the user can enter it again or delete it.
func TestAnAccountThatCannotBeOpenedIsShown(t *testing.T) {
	srv := caldavtest.New(t)
	w := newWorld(t)
	a := w.connect(srv.URL)
	spoil := func() {
		if err := w.st.SetSetting(w.ctx, "calendar_account:"+a.ID, `"AAAA"`); err != nil {
			t.Fatal(err)
		}
	}
	spoil()
	if l := w.overview(); len(l) != 1 || l[0].ID != a.ID || l[0].Status.State != calendars.StateSignIn || l[0].Status.Message == "" {
		t.Fatalf("%+v", l)
	}
	if w.mayUse("bot1") != 0 || w.mayUse("") != 1 {
		t.Fatal("who may use it")
	}
	_, _, err := w.s.Events(w.ctx, a.ID, days("2026-03-01", "2026-03-02"))
	w.says(err, "cannot read the sign-in")
	if got, err := w.s.Set(w.ctx, a.ID, input(srv.URL, "ada", caldavtest.Password)); err != nil || got.Status.State != calendars.StateOK || len(got.Calendars) != 3 || got.Name != "127.0.0.1" {
		t.Fatalf("%+v %v", got, err)
	}
	spoil()
	if err := w.s.Delete(w.ctx, a.ID); err != nil || len(w.overview()) != 0 {
		t.Fatal(err)
	}
}

func TestADatabaseFaultIsNotAMissingAccount(t *testing.T) {
	srv := caldavtest.New(t)
	w := newWorld(t)
	a := w.connect(srv.URL)
	w.st.Close()
	if l, err := w.s.ForBot(w.ctx, "bot1"); err == nil {
		t.Error("the bot lost its calendars without an error", l)
	}
	if _, err := w.s.Overview(w.ctx); err == nil {
		t.Error("the app shows no accounts")
	}
	if _, err := w.s.Check(w.ctx, a.ID); err == nil || errors.Is(err, store.ErrNotFound) {
		t.Error(err)
	}
}

func TestABotThatCannotBeLookedUpKeepsItsAccess(t *testing.T) {
	srv := caldavtest.New(t)
	w := newWorld(t)
	a := w.connect(srv.URL)
	if _, err := w.st.DB().Exec(`ALTER TABLE bots RENAME TO bots_away`); err != nil {
		t.Fatal(err)
	}
	if _, err := w.s.Set(w.ctx, a.ID, calendars.Input{BotIDs: &[]string{"bot1"}}); err == nil {
		t.Error("saved without an error")
	}
	if w.mayUse("bot1") != 1 {
		t.Error("the bot was taken out")
	}
}

func TestANextcloudIsFoundBelowItsHost(t *testing.T) {
	srv := caldavtest.New(t)
	var paths []string
	srv.On(func(method, path string) caldavtest.Fault {
		paths = append(paths, path)
		return caldavtest.Fault{Status: 401}
	})
	w := newWorld(t)
	in := input(srv.URL, "ada", "p")
	in.Provider = ptr("nextcloud")
	_, err := w.s.Set(w.ctx, "", in)
	if e, ok := errors.AsType[*httpx.Error](err); !ok || e.Code != "password" || !strings.Contains(e.Hint, "app password") {
		t.Fatal(err)
	}
	if !slices.Equal(paths, []string{"/remote.php/dav"}) {
		t.Fatal(paths)
	}
}

// late is a context whose time ends when end is called.
type late struct {
	context.Context
	over chan struct{}
}

func (l late) Done() <-chan struct{} { return l.over }
func (l late) Err() error {
	select {
	case <-l.over:
		return context.DeadlineExceeded
	default:
		return nil
	}
}
func (l late) end() { close(l.over) }

// A request that ran out of time is what the apps have to hear about.
func TestTheAppsAreToldThatAServerIsTooSlow(t *testing.T) {
	srv := caldavtest.New(t)
	w := newWorld(t)
	w.connect(srv.URL)
	sub, _, _, _ := w.bus.Subscribe(0, 16)
	defer sub.Close()
	arrived, release := hold(t, srv, "REPORT")
	ctx := late{w.ctx, make(chan struct{})}
	go func() { <-arrived; ctx.end() }()
	_, _, err := w.s.Events(ctx, w.id, days("2026-03-05", "2026-03-06"))
	release()
	w.says(err, "does not work now")
	select {
	case e := <-sub.C:
		if e.Type != calendars.TypeUpdated || w.state() != calendars.StateUnreachable {
			t.Error(e.Type, w.state())
		}
	default:
		t.Error("the apps were not told")
	}
}

// The answer to an old password comes after the new one was saved.
func TestAnOldSignInSaysNothingAboutTheNewOne(t *testing.T) {
	srv := caldavtest.New(t)
	w := newWorld(t)
	a := w.connect(srv.URL)
	arrived, release := hold(t, srv, "PROPFIND")
	done := make(chan error)
	go func() { _, err := w.s.Check(w.ctx, a.ID); done <- err }()
	<-arrived
	srv.SetPassword("new")
	if _, err := w.s.Set(w.ctx, a.ID, calendars.Input{Password: ptr("new")}); err != nil {
		t.Fatal(err)
	}
	release()
	if err := <-done; err != nil || w.state() != calendars.StateOK {
		t.Fatal(err, w.state())
	}
}

func TestTheStartLooksAtEachAccount(t *testing.T) {
	srv := caldavtest.New(t)
	w := newWorld(t)
	w.connect(srv.URL)
	srv.Down(true)
	w.s.Run(w.ctx)
	if w.state() != calendars.StateUnreachable {
		t.Fatal(w.state())
	}
}

// The place of the user or of the calendars is gone: that is about the server
// and not about an event.
func TestAUserWhoIsNotOnTheServerAnyMore(t *testing.T) {
	for _, gone := range []string{"/dav/principals/ada", caldavtest.Home} {
		srv := caldavtest.New(t)
		w := newWorld(t)
		a := w.connect(srv.URL)
		srv.On(func(_, path string) caldavtest.Fault {
			if strings.HasPrefix(path, gone) {
				return caldavtest.Fault{Status: 404}
			}
			return caldavtest.Fault{}
		})
		if _, err := w.s.Check(w.ctx, a.ID); err != nil || w.state() != calendars.StateUnreachable {
			t.Errorf("%s: %v %v", gone, w.state(), err)
		}
		w.now = w.now.Add(time.Hour)
		_, err := w.s.Event(w.ctx, w.id, "x")
		w.says(err, "There is no calendar server at this address")
	}
}

func TestACalendarThatIsGoneIsNamed(t *testing.T) {
	srv := caldavtest.New(t)
	w := newWorld(t)
	w.connect(srv.URL)
	for _, status := range []int{404, 409} { // servers say it in both ways
		srv.On(func(_, _ string) caldavtest.Fault { return caldavtest.Fault{Status: status} })
		p := timed("Call", "2026-03-09T09:00", "2026-03-09T09:15")
		p.Calendar = "Work"
		_, err := w.s.CreateEvent(w.ctx, w.id, p)
		w.says(err, `does not have the calendar "Work" any more, so nothing was added`)
	}
	srv.On(func(_, _ string) caldavtest.Fault { return caldavtest.Fault{Status: 404} })
	q := days("2026-03-01", "2026-05-01")
	q.Calendar = "Work"
	_, _, err := w.s.Events(w.ctx, w.id, q)
	w.says(err, `does not give the calendar "Work" any more`)
}

func TestASeriesThatBeginsInSomeYearsIsShown(t *testing.T) {
	w := newWorld(t)
	w.connect(caldavtest.New(t).URL)
	p := timed("Review", "2036-03-10T09:00", "2036-03-10T10:00")
	p.Repeat = &apple.Repeat{Every: "year"}
	if e := w.create(p); e.ID == "" || e.Title != "Review" || !e.Start.Equal(at("2036-03-10T09:00")) {
		t.Fatalf("%+v", e)
	}
}
