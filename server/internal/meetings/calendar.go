package meetings

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"acorn/internal/appevents"
	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/httpx"
	"acorn/internal/meetings/ics"
	"acorn/internal/ownserver"
	"acorn/internal/store"
	"acorn/internal/usertz"
)

const (
	aheadDays    = 7
	refreshEvery = 5 * time.Minute
)

const (
	PlanSend = "send"
	PlanSkip = "skip"
)

type call struct {
	ID       string    `json:"id"`
	Sources  []string  `json:"sources"`
	Title    string    `json:"title"`
	Start    time.Time `json:"start"`
	End      time.Time `json:"end"`
	Platform string    `json:"platform"`
	URL      string    `json:"url"`
	Calendar string    `json:"calendar"`
	People   []string  `json:"people"`
	Declined bool      `json:"declined,omitempty"`
	Series   []string  `json:"series,omitempty"`

	choice
}

type choice struct {
	Plan      string `json:"plan,omitempty"`
	BotID     string `json:"botId,omitempty"`
	MeetingID string `json:"meetingId,omitempty"`
	Tried     bool   `json:"tried,omitempty"`
}

type sourceState struct {
	Name    string     `json:"name"`
	ReadAt  *time.Time `json:"readAt,omitempty"`
	Problem string     `json:"problem,omitempty"`
}

type calendarCopy struct {
	Calls  []call                 `json:"calls"`
	States map[string]sourceState `json:"states"`
}

type upcomingState struct {
	copyMu  sync.Mutex
	reading sync.Mutex
	tried   time.Time
}

type feed struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	URL  string `json:"url"`
}

func (s *Service) feeds(ctx context.Context) ([]feed, error) {
	return openSealed[[]feed](ctx, s.Store, keyFeeds)
}

func (s *Service) calendar(ctx context.Context) (calendarCopy, error) {
	s.upcoming.copyMu.Lock()
	defer s.upcoming.copyMu.Unlock()
	return s.copyLocked(ctx)
}

func (s *Service) copyLocked(ctx context.Context) (calendarCopy, error) {
	c, err := load[calendarCopy](ctx, s.Store.Setting, keyUpcoming)
	for i := range c.Calls {
		if x := &c.Calls[i]; x.MeetingID == "-" {
			x.MeetingID, x.Tried = "", true
		}
	}
	return c, err
}

func (s *Service) saveCopyLocked(ctx context.Context, c calendarCopy) error {
	return s.Store.SetSetting(context.WithoutCancel(ctx), keyUpcoming, string(domain.MustJSON(c)))
}

func (s *Service) runCalendar(ctx context.Context) {
	tick := time.NewTicker(15 * time.Second)
	defer tick.Stop()
	staleAt := time.Time{}
	var reading sync.Mutex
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
		if time.Since(staleAt) > 10*time.Minute {
			staleAt = time.Now()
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
	s.upcoming.copyMu.Lock()
	defer s.upcoming.copyMu.Unlock()
	return s.upcoming.tried
}

const device = "device"

type reading struct {
	source, name string
	calls        []call
	err          error
}

func (s *Service) readAll(ctx context.Context, now time.Time) ([]reading, error) {
	feeds, err := s.feeds(ctx)
	if err != nil {
		return nil, err
	}
	accounts, err := s.Accounts(ctx)
	if err != nil {
		return nil, err
	}
	until := now.AddDate(0, 0, aheadDays)
	loc := usertz.Location(ctx, s.Store)
	out := make([]reading, 1+len(accounts)+len(feeds))
	var wg sync.WaitGroup
	wg.Go(func() {
		r := &out[0]
		r.source = device
		var list []appevents.Appointment
		_, r.name, list, r.err = s.Calendar(ctx, until)
		for _, a := range list {
			if c, ok := callOf(device, a); ok {
				r.calls = append(r.calls, c)
			}
		}
	})
	for i, acc := range accounts {
		wg.Go(func() {
			r := &out[1+i]
			r.source, r.name = acc.ID, acc.Name
			var list []appevents.Appointment
			list, r.err = s.OfAccount(ctx, acc.ID, until)
			for _, a := range list {
				if c, ok := callOf(acc.ID, a); ok {
					r.calls = append(r.calls, c)
				}
			}
		})
	}
	for i, f := range feeds {
		wg.Go(func() {
			r := &out[1+len(accounts)+i]
			r.source = f.ID
			var list []ics.Event
			r.name, list, r.err = readFeed(ctx, f.URL, now, until, loc)
			r.name = cmp.Or(f.Name, r.name)
			for _, e := range list {
				if c, ok := callOfFeed(f.ID, r.name, e); ok {
					r.calls = append(r.calls, c)
				}
			}
		})
	}
	wg.Wait()
	return out, nil
}

func (s *Service) Refresh(ctx context.Context) {
	up := &s.upcoming
	up.reading.Lock()
	defer up.reading.Unlock()
	up.copyMu.Lock()
	up.tried = time.Now()
	up.copyMu.Unlock()

	now := s.Now()
	reads, err := s.readAll(ctx, now)
	if err != nil {
		s.Log.Error("meetings: read the calendar", "err", err)
		return
	}
	if ctx.Err() != nil {
		return
	}
	fresh, changed, err := s.takeReadings(ctx, reads, now)
	if err != nil {
		s.Log.Error("meetings: save the calendar", "err", err)
		return
	}
	if changed {
		s.Bus.Publish(events.TypeMeetingsUpcoming, struct{}{})
	}
	s.followMoves(ctx, fresh)
	s.sendDue(ctx)
}

func (s *Service) takeReadings(ctx context.Context, reads []reading, now time.Time) (fresh calendarCopy, changed bool, err error) {
	s.upcoming.copyMu.Lock()
	defer s.upcoming.copyMu.Unlock()
	old, err := s.copyLocked(ctx)
	if err != nil {
		return old, false, err
	}
	fresh = mergeCalendar(old, reads, now)
	changed = string(domain.MustJSON(old.Calls)) != string(domain.MustJSON(fresh.Calls)) || !sameProblems(old.States, fresh.States)
	return fresh, changed, s.saveCopyLocked(ctx, fresh)
}

func mergeCalendar(old calendarCopy, reads []reading, now time.Time) calendarCopy {
	fresh := calendarCopy{States: map[string]sourceState{}}
	good := map[string]bool{}
	for _, r := range reads {
		st := old.States[r.source]
		st.Name = cmp.Or(r.name, st.Name)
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
	recent := func(c call) bool { return c.End.After(now.Add(-time.Hour)) }
	for _, c := range old.Calls {
		c.Sources = slices.DeleteFunc(slices.Clone(c.Sources), func(k string) bool {
			src, _, _ := strings.Cut(k, "|")
			_, exists := fresh.States[src]
			return good[src] || !exists
		})
		if len(c.Sources) > 0 && recent(c) {
			c.ID, c.choice = "", choice{}
			fresh.Calls = addCall(fresh.Calls, c)
		}
	}
	keepChoices(fresh.Calls, old.Calls, now)
	for _, c := range old.Calls {
		if (c.MeetingID != "" || c.Tried) && recent(c) && !slices.ContainsFunc(fresh.Calls, func(x call) bool { return x.ID == c.ID }) {
			c.Sources = nil
			fresh.Calls = append(fresh.Calls, c)
		}
	}
	slices.SortStableFunc(fresh.Calls, func(a, b call) int { return a.Start.Compare(b.Start) })
	return fresh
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

func callOf(source string, a appevents.Appointment) (call, bool) {
	l, ok := FindLink(a.URL, a.Place, a.Notes)
	if !ok || a.AllDay || a.Cancelled {
		return call{}, false
	}
	return call{Sources: []string{source + "|" + a.ID}, Title: titleOr(a.Title, l.Platform), Start: a.Start.UTC(), End: a.End.UTC(), Platform: l.Platform, URL: l.URL, Calendar: a.Calendar,
		People: firstN(a.People, 50), Declined: a.MyAnswer == "declined", Series: seriesKeys(source, a.SeriesID(), a.ID)}, true
}

func callOfFeed(id, name string, e ics.Event) (call, bool) {
	l, ok := FindLink(e.URL, e.Location, e.Notes)
	if !ok || e.AllDay || e.Cancelled {
		return call{}, false
	}
	return call{Sources: []string{id + "|" + e.ID}, Title: titleOr(e.Title, l.Platform), Start: e.Start.UTC(), End: e.End.UTC(), Platform: l.Platform, URL: l.URL, Calendar: name, People: firstN(e.People, 50), Series: seriesKeys(id, e.UID, e.ID)}, true
}

func seriesKeys(source, series, occurrence string) []string {
	if series == "" || series == occurrence {
		return nil
	}
	return []string{source + "|" + series}
}

func firstN(l []string, n int) []string {
	if len(l) > n {
		l = l[:n]
	}
	return domain.NonNil(l)
}

func addCall(list []call, c call) []call {
	for i := range list {
		x := &list[i]
		if x.URL == c.URL && x.Start.Equal(c.Start) {
			x.Sources = union(x.Sources, c.Sources)
			x.Series = union(x.Series, c.Series)
			if len(c.People) > len(x.People) {
				x.People = c.People
			}
			x.Declined = x.Declined && c.Declined
			return list
		}
	}
	return append(list, c)
}

func union(into, more []string) []string {
	for _, k := range more {
		if !slices.Contains(into, k) {
			into = append(into, k)
		}
	}
	return into
}

func keepChoices(now, old []call, at time.Time) {
	taken := map[string]bool{}
	match := func(same func(a, b call) bool) {
		for i := range now {
			if now[i].ID != "" {
				continue
			}
			for _, o := range old {
				if !taken[o.ID] && same(now[i], o) {
					now[i].ID, now[i].choice = o.ID, o.choice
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
		for _, o := range old {
			if o.ID == now[i].ID && now[i].Start.Sub(o.Start) > 5*time.Minute && now[i].Start.After(at) {
				now[i].MeetingID, now[i].Tried = "", false
			}
		}
	}
}

func (s *Service) followMoves(ctx context.Context, c calendarCopy) {
	open, err := s.Store.Meetings(ctx, store.MeetingFilter{Phase: store.OpenMeetings})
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

func (c call) auto(set Settings) bool {
	return set.AutoJoin && !c.Declined && joinable(c.Platform) && (set.AutoJoinOnly == "all" || len(c.People) > 1)
}

func (s *Service) sendDue(ctx context.Context) {
	set, now := s.Settings(ctx), s.Now()
	c, err := s.calendar(ctx)
	if err != nil {
		s.Log.Error("meetings: read the calendar", "err", err)
		return
	}
	for _, ev := range c.Calls {
		if ev.MeetingID != "" || ev.Tried || ev.Plan == PlanSkip || now.Before(ev.Start.Add(-earlyBy-15*time.Second)) {
			continue
		}
		byHand := ev.Plan == PlanSend
		if !byHand && !ev.auto(set) {
			continue
		}
		if byHand && now.After(ev.End.Add(-2*time.Minute)) || !byHand && now.After(ev.Start.Add(3*time.Minute)) {
			continue
		}
		m, _, err := s.Join(ctx, JoinRequest{URL: ev.URL, BotID: ev.BotID, Title: ev.Title, JoinAt: &ev.Start, eventID: ev.ID, eventEnd: &ev.End, people: ev.People})
		if err != nil {
			s.Log.Warn("meetings: a bot for a call in the calendar", "err", err)
			if ctx.Err() != nil {
				return
			}
			if b, berr := s.botFor(ctx, ev.BotID); berr == nil {
				_ = s.Notify(ctx, b.ID, "Could not join: "+ev.Title, full(err), nil)
			}
		}
		if _, cerr := s.changeCall(ctx, ev.ID, func(c *call) {
			if c.Tried = err != nil; !c.Tried {
				c.MeetingID = m.ID
			}
		}); cerr != nil && !errors.Is(cerr, errCallGone) {
			s.Log.Error("meetings: save the calendar", "err", cerr)
		}
	}
}

var errCallGone = httpx.Err(404, "not_found", "This call is not in the calendar any more.", "Refresh the list.")

func (s *Service) changeCall(ctx context.Context, id string, fn func(c *call)) (call, error) {
	s.upcoming.copyMu.Lock()
	defer s.upcoming.copyMu.Unlock()
	c, err := s.copyLocked(ctx)
	if err != nil {
		return call{}, err
	}
	i := slices.IndexFunc(c.Calls, func(x call) bool { return x.ID == id })
	if i < 0 {
		return call{}, errCallGone
	}
	fn(&c.Calls[i])
	if err := s.saveCopyLocked(ctx, c); err != nil {
		return call{}, err
	}
	s.Bus.Publish(events.TypeMeetingsUpcoming, struct{}{})
	return c.Calls[i], nil
}

func (s *Service) callByID(ctx context.Context, id string) (call, error) {
	c, err := s.calendar(ctx)
	if err != nil {
		return call{}, err
	}
	i := slices.IndexFunc(c.Calls, func(x call) bool { return x.ID == id })
	if i < 0 {
		return call{}, errCallGone
	}
	return c.Calls[i], nil
}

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
		Plan: c.Plan, Auto: c.auto(set), BotID: c.BotID, MeetingID: c.MeetingID, CanJoin: true}
	if u.BotID == "" {
		if b, err := s.botFor(ctx, ""); err == nil {
			u.BotID = b.ID
		}
	}
	if err := s.canJoin(ctx, c.Platform); err != nil {
		u.CanJoin, u.Why = false, full(err)
	}
	return u
}

func (s *Service) Upcoming(ctx context.Context) ([]Upcoming, error) {
	c, err := s.calendar(ctx)
	if err != nil {
		return nil, err
	}
	set := s.Settings(ctx)
	out := []Upcoming{}
	for _, x := range nextOfEachSeries(c.Calls, s.Now()) {
		out = append(out, s.upcomingOf(ctx, x, set))
	}
	return out, nil
}

func nextOfEachSeries(calls []call, now time.Time) []call {
	calls = slices.Clone(calls)
	slices.SortStableFunc(calls, func(a, b call) int { return a.Start.Compare(b.Start) })
	shown := map[string]bool{}
	var out []call
	for _, c := range calls {
		if !c.End.After(now) {
			continue
		}
		later := slices.ContainsFunc(c.Series, func(k string) bool { return shown[k] })
		for _, k := range c.Series {
			shown[k] = true
		}
		if !later {
			out = append(out, c)
		}
	}
	return out
}

func (s *Service) Plan(ctx context.Context, id, plan, botID string) (Upcoming, error) {
	if plan != PlanSend && plan != PlanSkip && plan != "" {
		return Upcoming{}, httpx.Invalid("plan must be send, skip or empty.", "")
	}
	c, err := s.callByID(ctx, id)
	if err != nil {
		return Upcoming{}, err
	}
	if botID != "" {
		if err := s.knownBot(ctx, botID); err != nil {
			return Upcoming{}, err
		}
	}
	if plan == PlanSend {
		if err := s.canJoin(ctx, c.Platform); err != nil {
			return Upcoming{}, err
		}
	}
	over, planned := false, false
	if c.MeetingID != "" {
		r, err := s.Store.Meeting(ctx, c.MeetingID)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return Upcoming{}, err
		}
		over, planned = err != nil || domain.MeetingEnded(r.State), err == nil && r.State == domain.MeetingScheduled
	}
	if plan != PlanSend && planned {
		if _, err := s.Leave(ctx, c.MeetingID); err != nil {
			return Upcoming{}, err
		}
	}
	c, err = s.changeCall(ctx, id, func(c *call) {
		c.Plan, c.BotID = plan, cmp.Or(botID, c.BotID)
		if plan == PlanSend {
			c.Tried = false
		}
		if plan == PlanSend && over || plan != PlanSend && planned {
			c.MeetingID = ""
		}
	})
	if err != nil {
		return Upcoming{}, err
	}
	if plan == PlanSend {
		s.sendDue(ctx)
		if c, err = s.callByID(ctx, id); err != nil {
			return Upcoming{}, err
		}
	}
	return s.upcomingOf(ctx, c, s.Settings(ctx)), nil
}

func (s *Service) sources(ctx context.Context) ([]CalendarSource, error) {
	c, err := s.calendar(ctx)
	if err != nil {
		return nil, err
	}
	d := c.States[device]
	out := []CalendarSource{{ID: device, Kind: "device", Name: cmp.Or(d.Name, "Calendar of your Mac or iPhone"), ReadAt: d.ReadAt, Problem: d.Problem}}
	accounts, err := s.Accounts(ctx)
	if err != nil {
		return nil, err
	}
	for _, a := range accounts {
		st := c.States[a.ID]
		out = append(out, CalendarSource{ID: a.ID, Kind: "account", Name: a.Name, ReadAt: st.ReadAt, Problem: st.Problem})
	}
	return append(out, s.feedSources(ctx, c)...), nil
}

const unreadable = "unreadable"

func (s *Service) feedSources(ctx context.Context, c calendarCopy) []CalendarSource {
	list, err := s.feeds(ctx)
	if err != nil {
		s.Log.Error("meetings: read the calendar addresses", "err", err)
		return []CalendarSource{{ID: unreadable, Kind: "feed", Name: "Your calendar addresses", Problem: "They cannot be read any more. Remove this entry and add them again."}}
	}
	out := []CalendarSource{}
	for _, f := range list {
		st := c.States[f.ID]
		name := cmp.Or(f.Name, st.Name)
		if name == "" {
			if u, err := url.Parse(f.URL); err == nil {
				name = u.Host
			}
		}
		out = append(out, CalendarSource{ID: f.ID, Kind: "feed", Name: name, ReadAt: st.ReadAt, Problem: st.Problem})
	}
	return out
}

func (s *Service) AddFeed(ctx context.Context, address, name string) error {
	address = strings.TrimSpace(address)
	for _, p := range []string{"webcal://", "webcals://"} {
		if strings.HasPrefix(strings.ToLower(address), p) {
			address = "https://" + address[len(p):]
		}
	}
	u, err := url.Parse(address)
	if err != nil || u.Host == "" || u.Scheme != "https" && u.Scheme != "http" {
		return httpx.Invalid("This is not a calendar address.", "It starts with https:// or webcal:// and often ends with .ics.")
	}
	now := s.Now()
	if _, _, err := readFeed(ctx, address, now, now.AddDate(0, 0, aheadDays), time.UTC); err != nil {
		return httpx.Err(400, "feed_unreadable", "There is no calendar at this address.", err.Error())
	}
	return s.changeFeeds(ctx, func(list []feed) ([]feed, error) {
		if slices.ContainsFunc(list, func(f feed) bool { return f.URL == address }) {
			return nil, httpx.Err(409, "exists", "This calendar is there already.", "")
		}
		return append(list, feed{ID: domain.NewID(), Name: domain.Truncate(strings.TrimSpace(name), 80), URL: address}), nil
	})
}

func (s *Service) RemoveFeed(ctx context.Context, id string) error {
	if id == unreadable {
		if err := seal(ctx, s.Store, keyFeeds, ""); err != nil {
			return err
		}
	}
	return s.changeFeeds(ctx, func(list []feed) ([]feed, error) {
		return slices.DeleteFunc(list, func(f feed) bool { return f.ID == id }), nil
	})
}

func (s *Service) changeFeeds(ctx context.Context, fn func([]feed) ([]feed, error)) error {
	err := func() error {
		s.setup.changing.Lock()
		defer s.setup.changing.Unlock()
		list, err := s.feeds(ctx)
		if err != nil {
			s.Log.Error("meetings: read the calendar addresses", "err", err)
			return httpx.Err(500, "unreadable", "Your calendar addresses cannot be read any more.", "Remove them in Settings › Meetings, then add them again.")
		}
		if list, err = fn(list); err != nil {
			return err
		}
		raw := ""
		if len(list) > 0 {
			raw = string(domain.MustJSON(list))
		}
		return seal(ctx, s.Store, keyFeeds, raw)
	}()
	if err != nil {
		return err
	}
	s.Refresh(ctx)
	s.publishSetup(ctx)
	return nil
}

var feedClient = ownserver.Reader(40 * time.Second)

func readFeed(ctx context.Context, address string, from, until time.Time, loc *time.Location) (string, []ics.Event, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", address, nil)
	if err != nil {
		return "", nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; calendar reader)")
	req.Header.Set("Accept", "text/calendar, */*")
	res, err := feedClient.Do(req)
	if err != nil {
		return "", nil, errors.New(ownserver.Explain(err))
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
