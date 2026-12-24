package meetings

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"acorn/internal/appevents"
	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/meetings/ics"
	"acorn/internal/store"
	"acorn/internal/usertz"
)

const (
	aheadDays    = 7
	refreshEvery = 5 * time.Minute
)

// What the user wants for a call of the calendar (Upcoming.Plan).
const (
	PlanSend = "send"
	PlanSkip = "skip"
)

// call is a date in the calendar with a link to a call. Its id is Acorn's:
// it stays when the date moves, and when another device reads the calendar.
type call struct {
	ID       string    `json:"id"`
	Sources  []string  `json:"sources"` // "<source>|<id there>"
	Title    string    `json:"title"`
	Start    time.Time `json:"start"`
	End      time.Time `json:"end"`
	Platform string    `json:"platform"`
	URL      string    `json:"url"`
	Calendar string    `json:"calendar"`
	People   []string  `json:"people"`
	Declined bool      `json:"declined,omitempty"`

	Plan  string `json:"plan,omitempty"`
	BotID string `json:"botId,omitempty"`
	// MeetingID: a bot was sent.
	MeetingID string `json:"meetingId,omitempty"`
}

// sourceState is how reading a calendar went.
type sourceState struct {
	Name    string     `json:"name"`
	ReadAt  *time.Time `json:"readAt,omitempty"`
	Problem string     `json:"problem,omitempty"`
}

type calendarCopy struct {
	Calls  []call                 `json:"calls"`
	States map[string]sourceState `json:"states"` // "device", or the id of a feed
}

type upcomingState struct {
	mu      sync.Mutex // guards the copy in the store
	reading sync.Mutex
	tried   time.Time
}

type feed struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	URL  string `json:"url"`
}

func (s *Service) feeds(ctx context.Context) []feed {
	raw, _ := s.Store.OpenSetting(ctx, keyFeeds)
	list, _ := decode[[]feed](raw)
	return list
}

func (s *Service) copyOf(ctx context.Context) calendarCopy {
	raw, _ := s.Store.Setting(ctx, keyUpcoming)
	c, _ := decode[calendarCopy](raw)
	if c.States == nil {
		c.States = map[string]sourceState{}
	}
	return c
}

func (s *Service) saveCopy(ctx context.Context, c calendarCopy) {
	if err := s.Store.SetSetting(context.WithoutCancel(ctx), keyUpcoming, string(domain.MustJSON(c))); err != nil {
		s.Log.Error("meetings: save the calendar", "err", err)
	}
}

// runCalendar keeps the copy of the calendar fresh and sends bots to calls
// that begin, until ctx ends.
func (s *Service) runCalendar(ctx context.Context) {
	tick := time.NewTicker(15 * time.Second)
	defer tick.Stop()
	calAt := time.Time{}
	var reading sync.Mutex // one background read at a time
	for {
		on := s.on(ctx)
		if on && time.Since(s.triedAt()) > refreshEvery && reading.TryLock() {
			if !s.spawn(func(ctx context.Context) { defer reading.Unlock(); s.Refresh(ctx) }) {
				reading.Unlock()
			}
		}
		if on {
			s.sendDue(ctx)
		}
		if time.Since(calAt) > 10*time.Minute {
			calAt = time.Now()
			if on {
				s.spawn(s.importCal)
			}
			s.closeStale(ctx)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func (s *Service) triedAt() time.Time {
	s.upcoming.mu.Lock()
	defer s.upcoming.mu.Unlock()
	return s.upcoming.tried
}

// Refresh reads all calendars now.
func (s *Service) Refresh(ctx context.Context) {
	up := &s.upcoming
	up.reading.Lock()
	defer up.reading.Unlock()
	up.mu.Lock()
	up.tried = time.Now()
	up.mu.Unlock()

	now := s.Now()
	until := now.AddDate(0, 0, aheadDays)
	loc := usertz.Location(ctx, s.Store)
	type read struct {
		source, name string
		calls        []call
		err          error
	}
	feeds := s.feeds(ctx)
	ch := make(chan read, len(feeds)+1)
	n := 0
	if s.Calendar != nil {
		n++
		go func() {
			_, name, list, err := s.Calendar(ctx, until)
			r := read{source: "device", name: name, err: err}
			for _, a := range list {
				if c, ok := callOf(a); ok {
					r.calls = append(r.calls, c)
				}
			}
			ch <- r
		}()
	}
	for _, f := range feeds {
		n++
		go func() {
			name, list, err := readFeed(ctx, f.URL, now, until, loc)
			if f.Name != "" {
				name = f.Name
			}
			r := read{source: f.ID, name: name, err: err}
			for _, e := range list {
				if c, ok := callOfFeed(f.ID, name, e); ok {
					r.calls = append(r.calls, c)
				}
			}
			ch <- r
		}()
	}
	var reads []read
	for range n {
		reads = append(reads, <-ch)
	}
	if ctx.Err() != nil {
		return
	}

	up.mu.Lock()
	old := s.copyOf(ctx)
	fresh := calendarCopy{States: map[string]sourceState{}}
	good := map[string]bool{}
	for _, r := range reads {
		st := old.States[r.source]
		if r.name != "" {
			st.Name = r.name
		}
		if r.err != nil {
			st.Problem = domain.Truncate(r.err.Error(), 300)
		} else {
			st.ReadAt, st.Problem = &now, ""
			good[r.source] = true
			for _, c := range r.calls {
				fresh.Calls = addCall(fresh.Calls, c)
			}
		}
		fresh.States[r.source] = st
	}
	// What could not be read now stays as it was.
	for _, c := range old.Calls {
		c.Sources = slices.DeleteFunc(slices.Clone(c.Sources), func(k string) bool {
			src, _, _ := strings.Cut(k, "|")
			_, exists := fresh.States[src]
			return good[src] || !exists
		})
		if len(c.Sources) > 0 && c.End.After(now.Add(-time.Hour)) {
			c.ID, c.Plan, c.BotID, c.MeetingID = "", "", "", ""
			fresh.Calls = addCall(fresh.Calls, c)
		}
	}
	keepChoices(fresh.Calls, old.Calls, now)
	for _, c := range old.Calls { // a call that just began is gone from "from now on"
		if c.MeetingID != "" && c.End.After(now.Add(-time.Hour)) && !slices.ContainsFunc(fresh.Calls, func(x call) bool { return x.ID == c.ID }) {
			c.Sources = nil
			fresh.Calls = append(fresh.Calls, c)
		}
	}
	slices.SortStableFunc(fresh.Calls, func(a, b call) int { return a.Start.Compare(b.Start) })
	changed := string(domain.MustJSON(old.Calls)) != string(domain.MustJSON(fresh.Calls)) || !sameProblems(old.States, fresh.States)
	s.saveCopy(ctx, fresh)
	up.mu.Unlock()

	if changed {
		s.Bus.Publish(events.TypeMeetingsUpcoming, struct{}{})
	}
	s.followMoves(ctx, fresh, good)
	s.sendDue(ctx)
}

func sameProblems(a, b map[string]sourceState) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if w, ok := b[k]; !ok || v.Problem != w.Problem || v.Name != w.Name {
			return false
		}
	}
	return true
}

func callOf(a appevents.Appointment) (call, bool) {
	l, ok := FindLink(a.URL, a.Place, a.Notes)
	if !ok || a.AllDay || a.Cancelled {
		return call{}, false
	}
	return call{Sources: []string{"device|" + a.ID}, Title: titleOr(a.Title, l), Start: a.Start.UTC(), End: a.End.UTC(), Platform: l.Platform, URL: l.URL, Calendar: a.Calendar,
		People: firstN(a.People, 50), Declined: a.MyAnswer == "declined"}, true
}

func callOfFeed(id, name string, e ics.Event) (call, bool) {
	l, ok := FindLink(e.URL, e.Location, e.Notes)
	if !ok || e.AllDay || e.Cancelled {
		return call{}, false
	}
	return call{Sources: []string{id + "|" + e.ID}, Title: titleOr(e.Title, l), Start: e.Start.UTC(), End: e.End.UTC(), Platform: l.Platform, URL: l.URL, Calendar: name, People: firstN(e.People, 50)}, true
}

func titleOr(t string, l Link) string {
	if t = strings.TrimSpace(t); t != "" {
		return domain.Truncate(t, 200)
	}
	return PlatformName(l.Platform) + " call"
}

func firstN(l []string, n int) []string {
	if len(l) > n {
		l = l[:n]
	}
	return domain.NonNil(l)
}

// addCall adds a call, or joins it with the same one from another calendar.
func addCall(list []call, c call) []call {
	for i := range list {
		x := &list[i]
		if x.URL == c.URL && x.Start.Equal(c.Start) {
			for _, src := range c.Sources {
				if !slices.Contains(x.Sources, src) {
					x.Sources = append(x.Sources, src)
				}
			}
			if len(c.People) > len(x.People) {
				x.People = c.People
			}
			x.Declined = x.Declined && c.Declined
			return list
		}
	}
	return append(list, c)
}

// keepChoices gives calls the ids and choices they had: by their id in the
// calendar, else by link and time (another device has other ids).
func keepChoices(now, old []call, at time.Time) {
	taken := map[string]bool{}
	match := func(same func(a, b call) bool) {
		for i := range now {
			if now[i].ID != "" {
				continue
			}
			for _, o := range old {
				if !taken[o.ID] && same(now[i], o) {
					now[i].ID, now[i].Plan, now[i].BotID, now[i].MeetingID = o.ID, o.Plan, o.BotID, o.MeetingID
					taken[o.ID] = true
					break
				}
			}
		}
	}
	match(func(a, b call) bool {
		return slices.ContainsFunc(a.Sources, func(k string) bool { return slices.Contains(b.Sources, k) })
	})
	match(func(a, b call) bool { return a.URL == b.URL && a.Start.Equal(b.Start) })
	for i := range now {
		if now[i].ID == "" {
			now[i].ID = domain.NewID()
		}
		// The bot was there, and the call was put off to a later time.
		if now[i].MeetingID != "" {
			for _, o := range old {
				if o.ID == now[i].ID && now[i].Start.Sub(o.Start) > 5*time.Minute && now[i].Start.After(at) {
					now[i].MeetingID = ""
				}
			}
		}
	}
}

// followMoves brings planned meetings to the new times of their dates.
func (s *Service) followMoves(ctx context.Context, c calendarCopy, good map[string]bool) {
	open, err := s.Store.Meetings(ctx, store.MeetingFilter{Open: true})
	if err != nil {
		return
	}
	for _, r := range open {
		if r.State != domain.MeetingScheduled || r.EventID == "" {
			continue
		}
		i := slices.IndexFunc(c.Calls, func(x call) bool { return x.ID == r.EventID })
		if i < 0 || r.JoinAt != nil && r.JoinAt.Equal(c.Calls[i].Start) && r.URL == c.Calls[i].URL {
			continue
		}
		ev := c.Calls[i]
		if _, err := s.change(ctx, r.ID, func(r *store.MeetingRecord) error {
			r.JoinAt, r.URL, r.Platform, r.Work.EventEnd = &ev.Start, ev.URL, ev.Platform, &ev.End
			return nil
		}); err == nil {
			s.watch(r.ID)
		}
	}
}

// auto reports whether the switch sends a bot to a call.
func (c call) auto(set Settings) bool {
	return set.AutoJoin && !c.Declined && joinable(c.Platform) && (set.AutoJoinOnly == "all" || len(c.People) > 1)
}

// sendDue sends bots to the calls that begin.
func (s *Service) sendDue(ctx context.Context) {
	set, now := s.Settings(ctx), s.Now()
	s.upcoming.mu.Lock()
	c := s.copyOf(ctx)
	s.upcoming.mu.Unlock()
	for _, ev := range c.Calls {
		if ev.MeetingID != "" || ev.Plan == PlanSkip || now.Before(ev.Start.Add(-earlyBy-15*time.Second)) {
			continue
		}
		byHand := ev.Plan == PlanSend
		if !byHand && !ev.auto(set) {
			continue
		}
		// Too late: the server was off. The switch must also not send bots
		// into calls that run already when the user turns it on.
		if byHand && now.After(ev.End.Add(-2*time.Minute)) || !byHand && now.After(ev.Start.Add(3*time.Minute)) {
			continue
		}
		m, _, err := s.Join(ctx, JoinRequest{URL: ev.URL, BotID: ev.BotID, Title: ev.Title, JoinAt: &ev.Start, EventID: ev.ID, eventEnd: &ev.End, people: ev.People})
		id := m.ID
		if err != nil {
			s.Log.Warn("meetings: a bot for a call in the calendar", "err", err)
			if ctx.Err() != nil {
				return
			}
			if s.Notify != nil {
				if b, berr := s.botFor(ctx, ev.BotID); berr == nil {
					_ = s.Notify(ctx, b.ID, "Could not join: "+ev.Title, err.Error(), nil)
				}
			}
			id = "-" // once is enough
		}
		s.changeCall(ctx, ev.ID, func(c *call) { c.MeetingID = id })
	}
}

func (s *Service) changeCall(ctx context.Context, id string, fn func(c *call)) (call, bool) {
	s.upcoming.mu.Lock()
	defer s.upcoming.mu.Unlock()
	c := s.copyOf(ctx)
	for i := range c.Calls {
		if c.Calls[i].ID == id {
			fn(&c.Calls[i])
			s.saveCopy(ctx, c)
			s.Bus.Publish(events.TypeMeetingsUpcoming, struct{}{})
			return c.Calls[i], true
		}
	}
	return call{}, false
}

// Upcoming is a call that is in the calendar.
type Upcoming struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	Start     time.Time `json:"start"`
	End       time.Time `json:"end"`
	Platform  string    `json:"platform"`
	URL       string    `json:"url"`
	Calendar  string    `json:"calendar"`
	People    []string  `json:"people"`
	Plan      string    `json:"plan"`
	Auto      bool      `json:"auto"`
	BotID     string    `json:"botId"`
	MeetingID string    `json:"meetingId,omitempty"`
	CanJoin   bool      `json:"canJoin"`
	Why       string    `json:"why,omitempty"`
}

func (s *Service) upcomingOf(ctx context.Context, c call, set Settings) Upcoming {
	u := Upcoming{ID: c.ID, Title: c.Title, Start: c.Start, End: c.End, Platform: c.Platform, URL: c.URL, Calendar: c.Calendar, People: domain.NonNil(c.People),
		Plan: c.Plan, Auto: c.auto(set), BotID: c.BotID, CanJoin: true}
	if c.MeetingID != "-" {
		u.MeetingID = c.MeetingID
	}
	if u.BotID == "" {
		if b, err := s.botFor(ctx, ""); err == nil {
			u.BotID = b.ID
		}
	}
	if err := s.canJoin(ctx, c.Platform); err != nil {
		u.CanJoin, u.Why = false, err.Error()
	}
	return u
}

// Upcoming lists the calls of the next days.
func (s *Service) Upcoming(ctx context.Context) []Upcoming {
	s.upcoming.mu.Lock()
	c := s.copyOf(ctx)
	s.upcoming.mu.Unlock()
	set, now := s.Settings(ctx), s.Now()
	out := []Upcoming{}
	for _, x := range c.Calls {
		if x.End.After(now) {
			out = append(out, s.upcomingOf(ctx, x, set))
		}
	}
	return out
}

// Plan keeps what the user wants for a call. A call that runs already gets
// its bot now.
func (s *Service) Plan(ctx context.Context, id, plan, botID string) (Upcoming, error) {
	if plan != PlanSend && plan != PlanSkip && plan != "" {
		return Upcoming{}, fault(400, "invalid", "plan must be send, skip or empty.", "")
	}
	s.upcoming.mu.Lock()
	c := s.copyOf(ctx)
	s.upcoming.mu.Unlock()
	i := slices.IndexFunc(c.Calls, func(x call) bool { return x.ID == id })
	if i < 0 {
		return Upcoming{}, fault(404, "not_found", "This call is not in the calendar any more.", "Refresh the list.")
	}
	if botID != "" {
		if _, err := s.Store.Bot(ctx, botID); err != nil {
			return Upcoming{}, err
		}
	}
	if plan == PlanSend {
		if err := s.canJoin(ctx, c.Calls[i].Platform); err != nil {
			return Upcoming{}, err
		}
	}
	out, ok := s.changeCall(ctx, id, func(c *call) {
		c.Plan = plan
		if botID != "" {
			c.BotID = botID
		}
		if plan == PlanSend && c.MeetingID == "-" {
			c.MeetingID = ""
		}
	})
	if !ok {
		return Upcoming{}, fault(404, "not_found", "This call is not in the calendar any more.", "Refresh the list.")
	}
	if plan == PlanSend {
		// A bot that was there and is gone can be sent again.
		if r, err := s.Store.Meeting(ctx, out.MeetingID); out.MeetingID != "" && (err != nil || domain.MeetingEnded(r.State)) {
			s.changeCall(ctx, id, func(c *call) { c.MeetingID = "" })
		}
		s.sendDue(ctx)
	} else if r, err := s.Store.Meeting(ctx, out.MeetingID); err == nil && r.State == domain.MeetingScheduled {
		_, _ = s.Leave(ctx, r.ID)
		s.changeCall(ctx, id, func(c *call) { c.MeetingID = "" })
	}
	s.upcoming.mu.Lock()
	c = s.copyOf(ctx)
	s.upcoming.mu.Unlock()
	for _, x := range c.Calls {
		if x.ID == id {
			out = x
		}
	}
	return s.upcomingOf(ctx, out, s.Settings(ctx)), nil
}

// sources lists the calendars with how reading them went.
func (s *Service) sources(ctx context.Context) []CalendarSource {
	s.upcoming.mu.Lock()
	c := s.copyOf(ctx)
	s.upcoming.mu.Unlock()
	d := c.States["device"]
	name := d.Name
	if name == "" {
		name = "Calendar of your Mac or iPhone"
	}
	out := []CalendarSource{{ID: "device", Kind: "device", Name: name, ReadAt: d.ReadAt, Problem: d.Problem}}
	return append(out, s.feedSources(ctx)...)
}

func (s *Service) feedSources(ctx context.Context) []CalendarSource {
	s.upcoming.mu.Lock()
	c := s.copyOf(ctx)
	s.upcoming.mu.Unlock()
	out := []CalendarSource{}
	for _, f := range s.feeds(ctx) {
		st := c.States[f.ID]
		name := f.Name
		if name == "" {
			name = st.Name
		}
		if name == "" {
			if u, err := url.Parse(f.URL); err == nil {
				name = u.Host
			}
		}
		out = append(out, CalendarSource{ID: f.ID, Kind: "feed", Name: name, ReadAt: st.ReadAt, Problem: st.Problem})
	}
	return out
}

// AddFeed adds a calendar address, after reading it once.
func (s *Service) AddFeed(ctx context.Context, address, name string) error {
	address = strings.TrimSpace(address)
	for _, p := range []string{"webcal://", "webcals://"} {
		if strings.HasPrefix(strings.ToLower(address), p) {
			address = "https://" + address[len(p):]
		}
	}
	u, err := url.Parse(address)
	if err != nil || u.Host == "" || u.Scheme != "https" && u.Scheme != "http" {
		return fault(400, "invalid", "This is not a calendar address.", "It starts with https:// or webcal:// and often ends with .ics.")
	}
	now := s.Now()
	if _, _, err := readFeed(ctx, address, now, now.AddDate(0, 0, aheadDays), time.UTC); err != nil {
		return fault(400, "feed_unreadable", "There is no calendar at this address.", err.Error())
	}
	s.setup.changing.Lock()
	list := s.feeds(ctx)
	if slices.ContainsFunc(list, func(f feed) bool { return f.URL == address }) {
		s.setup.changing.Unlock()
		return fault(409, "exists", "This calendar is there already.", "")
	}
	list = append(list, feed{ID: domain.NewID(), Name: domain.Truncate(strings.TrimSpace(name), 80), URL: address})
	err = s.Store.SealSetting(ctx, keyFeeds, string(domain.MustJSON(list)))
	s.setup.changing.Unlock()
	if err != nil {
		return err
	}
	s.Refresh(ctx)
	s.publishSetup(ctx)
	return nil
}

// RemoveFeed forgets a calendar address.
func (s *Service) RemoveFeed(ctx context.Context, id string) error {
	s.setup.changing.Lock()
	list := slices.DeleteFunc(s.feeds(ctx), func(f feed) bool { return f.ID == id })
	raw := ""
	if len(list) > 0 {
		raw = string(domain.MustJSON(list))
	}
	err := s.Store.SealSetting(ctx, keyFeeds, raw)
	s.setup.changing.Unlock()
	if err != nil {
		return err
	}
	s.Refresh(ctx)
	s.publishSetup(ctx)
	return nil
}

var feedClient = &http.Client{Timeout: 40 * time.Second}

// unanswered says in plain words why an address gave nothing, without the
// address: it is a secret.
func unanswered(err error) error {
	var dns *net.DNSError
	var cert *tls.CertificateVerificationError
	var u *url.Error
	switch {
	case errors.As(err, &dns) && dns.IsNotFound:
		return errors.New("There is no server at this address. Check it for a typing mistake.")
	case errors.As(err, &cert):
		return errors.New("The server at this address has no valid certificate.")
	case errors.As(err, &u) && u.Timeout():
		return errors.New("The address did not answer in time.")
	}
	return errors.New("The address does not answer. Check it, or try again later.")
}

func readFeed(ctx context.Context, address string, from, until time.Time, loc *time.Location) (string, []ics.Event, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", address, nil)
	if err != nil {
		return "", nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; calendar reader)")
	req.Header.Set("Accept", "text/calendar, */*")
	res, err := feedClient.Do(req)
	if err != nil {
		return "", nil, unanswered(err)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return "", nil, fmt.Errorf("The address answers with an error (%d).", res.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, 40<<20))
	if err != nil {
		return "", nil, errors.New("The calendar broke off in the middle. Acorn tries again by itself.")
	}
	name, list, err := ics.Parse(string(raw), from, until, loc)
	if err != nil {
		return "", nil, fmt.Errorf("The address holds no calendar. Copy the address that ends with .ics.")
	}
	return name, list, nil
}
