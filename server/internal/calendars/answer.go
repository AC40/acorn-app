package calendars

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"acorn/internal/apple"
	"acorn/internal/meetings/ics"
	"acorn/internal/store"
)

func no(format string, a ...any) error { return apple.Error{What: fmt.Sprintf(format, a...)} }

type call struct {
	s   *Service
	a   account
	c   *dav
	loc *time.Location
}

func ask[T any](ctx context.Context, s *Service, id string, do func(call) (T, error)) (T, error) {
	var none T
	a, err := s.fresh(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return none, no("This calendar account is no longer connected to Acorn.")
	}
	if err != nil {
		return none, words(a, err)
	}
	c, err := s.client(a)
	if err != nil {
		return none, words(a, err)
	}
	out, err := do(call{s: s, a: a, c: c, loc: s.loc(ctx)})
	if _, said := errors.AsType[apple.Error](err); said {
		return none, err
	}
	if s.note(ctx, a, err); err != nil {
		return none, words(a, err)
	}
	return out, nil
}

func words(a account, err error) error {
	_, open := errors.AsType[unsure](err)
	_, half := errors.AsType[twice](err)
	switch {
	case errors.Is(err, context.Canceled):
		return err
	case half:
		return apple.Error{What: "The dates from this one on are there as a new series, but it is not sure that the old series ends before them. They may be there twice.",
			Next: "Do not send the change again. Read the events after this date, and tell the user."}
	case open:
		return apple.Error{What: fmt.Sprintf("The server of %s gave no clear answer, so it is not known whether this was done.", a.Name),
			Next: "Do not send it again. Look first whether it is there, and tell the user."}
	case errors.Is(err, errUnreadable):
		return apple.Error{What: "Acorn cannot read the sign-in of this calendar account any more.", Todo: "open Settings › Connections and enter it again, or delete the account.", Away: true}
	case errors.Is(err, errSignIn):
		return apple.Error{What: fmt.Sprintf("%s does not accept the password for the calendar any more.", a.Name),
			Todo: fmt.Sprintf("open Settings › Connections, choose %s and enter a new password.", a.Name), Away: true}
	case errors.Is(err, errNotFound), errors.Is(err, ics.ErrNoDate):
		return apple.Error{What: "This event is not there.", Next: "It may have been deleted or changed. Search again for the current id."}
	case errors.Is(err, errChanged):
		return apple.Error{What: "The event was changed in the meantime, so nothing was done.", Next: "Read it again, and ask again if it is still wanted."}
	case errors.Is(err, errRefused):
		return apple.Error{What: fmt.Sprintf("%s does not allow this. The calendar may be read-only.", a.Name), Next: "Tell the user."}
	case errors.Is(err, errNotTaken):
		return apple.Error{What: fmt.Sprintf("The server of %s did not take the event, so nothing was changed.", a.Name), Next: "Tell the user."}
	case errors.Is(err, ics.ErrNotCalendar):
		return no("The server of %s sent an event that cannot be read.", a.Name)
	case errors.Is(err, errTooMuch), stateOf(err) == StateUnreachable:
		return apple.Error{What: fmt.Sprintf("The calendar server of %s does not work now: %s", a.Name, plain(err)), Next: "Try again later.", Away: true}
	}
	return err
}

func (s *Service) Calendars(ctx context.Context, id string) ([]apple.CalendarRow, error) {
	return ask(ctx, s, id, func(k call) ([]apple.CalendarRow, error) {
		std, _ := k.a.standard()
		var rows []apple.CalendarRow
		for _, c := range k.a.Calendars {
			rows = append(rows, apple.CalendarRow{Name: c.Name, Account: k.a.Name, ReadOnly: c.ReadOnly, Default: c.URL == std.URL})
		}
		return rows, nil
	})
}

func (k call) named(name string) ([]Calendar, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return k.a.Calendars, nil
	}
	var out []Calendar
	var all []string
	for _, c := range k.a.Calendars {
		if strings.EqualFold(c.Name, name) {
			out = append(out, c)
		}
		all = append(all, c.Name)
	}
	if len(out) == 0 {
		return nil, no("%s has no calendar %q. It has: %s.", k.a.Name, name, strings.Join(all, ", "))
	}
	return out, nil
}

func (s *Service) Events(ctx context.Context, id string, q apple.EventQuery) (l []apple.Event, notRead []string, err error) {
	l, err = ask(ctx, s, id, func(k call) (l []apple.Event, err error) {
		l, notRead, err = k.events(ctx, q)
		return l, err
	})
	return l, notRead, err
}

func (k call) events(ctx context.Context, q apple.EventQuery) (all []apple.Event, notRead []string, err error) {
	cals, err := k.named(q.Calendar)
	if err != nil {
		return nil, nil, err
	}
	type part struct {
		events []apple.Event
		broken int
		err    error
	}
	parts := make([]part, len(cals))
	var wg sync.WaitGroup
	slots := make(chan struct{}, 4)
	for i, c := range cals {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			p := &parts[i]
			p.events, p.broken, p.err = k.between(ctx, c, q.From, q.To)
		})
	}
	wg.Wait()
	leftOut := func(cal Calendar, what string) {
		notRead = append(notRead, fmt.Sprintf("%s, calendar %s: %s", k.a.Name, cal.Name, what))
		k.s.Log.Info("calendars: something was left out", "account", k.a.ID, "calendar", cal.URL, "what", what)
	}
	for i, p := range parts {
		switch gone := errors.Is(p.err, errNotFound) || errors.Is(p.err, errRefused); {
		case p.err != nil && gone && len(cals) > 1:
			leftOut(cals[i], p.err.Error())
		case p.err != nil && gone:
			return nil, nil, no("%s does not give the calendar %q any more: %v. Tell the user.", k.a.Name, cals[i].Name, p.err)
		case p.err != nil:
			return nil, nil, p.err
		case p.broken > 0:
			leftOut(cals[i], fmt.Sprintf("events that cannot be read: %d", p.broken))
		}
		all = append(all, p.events...)
	}
	if text := strings.ToLower(strings.TrimSpace(q.Query)); text != "" {
		all = slices.DeleteFunc(all, func(e apple.Event) bool { return !holds(e, text) })
	}
	slices.SortStableFunc(all, func(a, b apple.Event) int { return a.Start.Compare(b.Start) })
	return all, notRead, nil
}

func holds(e apple.Event, text string) bool {
	all := e.Title + "\n" + e.Location + "\n" + e.Notes + "\n" + e.Organizer
	for _, p := range e.Attendees {
		all += "\n" + p.Name + "\n" + p.Email
	}
	return strings.Contains(strings.ToLower(all), text)
}

func (k call) between(ctx context.Context, cal Calendar, from, to time.Time) (out []apple.Event, broken int, err error) {
	u, err := url.Parse(cal.URL)
	if err != nil {
		return nil, 0, errNoDAV
	}
	// An all-day event has no zone, and the server may count it in another
	// one. The exact range is taken here.
	objects, err := k.c.between(ctx, u, from.Add(-26*time.Hour), to.Add(26*time.Hour))
	for _, o := range objects {
		_, l, err := ics.Parse(o.data, from, to, k.loc)
		if err != nil {
			broken++
		}
		for _, e := range l {
			out = append(out, k.event(cal, o, e))
		}
	}
	return out, broken, err
}

var answers = map[string]string{"ACCEPTED": "accepted", "DECLINED": "declined", "TENTATIVE": "maybe", "NEEDS-ACTION": "no answer yet"}

func (k call) event(cal Calendar, o object, e ics.Event) apple.Event {
	id := base64.RawURLEncoding.EncodeToString([]byte(o.at.EscapedPath()))
	w := apple.Event{ID: id, Version: o.tag, Title: e.Title, Start: e.Start.UTC(), End: e.End.UTC(), AllDay: e.AllDay,
		Calendar: cal.Name, Location: e.Location, Notes: e.Notes, URL: e.URL, Organizer: e.Organizer, Free: e.Free, AlarmMinutes: e.Alarms}
	if e.Instance != "" {
		w.ID, w.Series = id+"@"+e.Instance, id
	}
	if e.AllDay {
		last := e.End.AddDate(0, 0, -1)
		if last.Before(e.Start) {
			last = e.Start
		}
		w.FirstDay, w.LastDay = apple.DayOf(e.Start), apple.DayOf(last)
	}
	switch {
	case e.Cancelled:
		w.Status = "cancelled"
	case e.Tentative:
		w.Status = "tentative"
	}
	switch {
	case e.Rule != "":
		w.Repeats = ics.RuleText(e.Rule, k.loc)
	case e.Instance != "":
		w.Repeats = "one changed date of a repeating event"
	}
	for _, p := range e.Attendees {
		x := apple.Attendee{Name: p.Name, Email: p.Mail, Answer: answers[p.Answer]}
		w.Attendees = append(w.Attendees, x)
		if k.me(p.Mail) {
			w.MyAnswer = x.Answer
		}
	}
	invited := (e.OrganizerMail != "" || e.Organizer != "") && !k.me(e.OrganizerMail)
	w.ReadOnly = cal.ReadOnly || invited
	w.FromOthers = invited || cal.ReadOnly || cal.Shared
	return w
}

func (k call) me(mail string) bool {
	return mail != "" && (strings.EqualFold(mail, k.a.User) || slices.Contains(k.a.Addresses, strings.ToLower(mail)))
}

type spot struct {
	cal      Calendar
	o        object
	instance string
}

func (k call) find(ctx context.Context, id string) (spot, error) {
	id, instance, _ := strings.Cut(id, "@")
	raw, err := base64.RawURLEncoding.DecodeString(id)
	if err != nil {
		return spot{}, errNotFound
	}
	for _, c := range k.a.Calendars {
		base, err := url.Parse(c.URL)
		if err != nil {
			continue
		}
		file, ok := strings.CutPrefix(string(raw), strings.TrimSuffix(base.EscapedPath(), "/")+"/")
		if !ok || !fileName(file) {
			continue
		}
		at, err := base.Parse(string(raw))
		if err != nil || at.Host != base.Host {
			continue
		}
		o, err := k.c.get(ctx, at)
		return spot{c, o, instance}, err
	}
	return spot{}, errNotFound
}

// fileName reports whether a piece of an address is the name of one file. It
// looks at the name behind the escapes too: a server or a proxy before it may
// take them out and then walk up a "../".
func fileName(escaped string) bool {
	name, err := url.PathUnescape(escaped)
	return err == nil && name != "" && name != "." && name != ".." && !strings.ContainsAny(escaped, "?#") && !strings.ContainsAny(name, `/\`)
}

var (
	firstOfAll = time.Date(1900, 1, 1, 0, 0, 0, 0, time.UTC)
	lastOfAll  = time.Date(2200, 1, 1, 0, 0, 0, 0, time.UTC)
)

func (k call) date(at spot) (apple.Event, error) {
	from, to := firstOfAll, lastOfAll
	if at.instance != "" {
		day, err := time.Parse("20060102", at.instance[:min(len(at.instance), 8)])
		if err != nil {
			return apple.Event{}, ics.ErrNoDate
		}
		from, to = day.AddDate(-1, 0, 0), day.AddDate(1, 0, 0)
	}
	_, l, err := ics.Parse(at.o.data, from, to, k.loc)
	if err != nil {
		return apple.Event{}, err
	}
	for _, e := range l {
		if e.Instance == at.instance {
			return k.event(at.cal, at.o, e), nil
		}
	}
	return apple.Event{}, ics.ErrNoDate
}

func (s *Service) Event(ctx context.Context, account, id string) (apple.Event, error) {
	return ask(ctx, s, account, func(k call) (apple.Event, error) {
		at, err := k.find(ctx, id)
		if err != nil {
			return apple.Event{}, err
		}
		return k.date(at)
	})
}

var (
	freqs    = map[string]string{"day": "DAILY", "week": "WEEKLY", "month": "MONTHLY", "year": "YEARLY"}
	weekdays = map[string]time.Weekday{"mon": time.Monday, "tue": time.Tuesday, "wed": time.Wednesday, "thu": time.Thursday, "fri": time.Friday, "sat": time.Saturday, "sun": time.Sunday}
)

func (k call) change(p apple.EventDraft) ics.Change {
	ch := ics.Change{Title: p.Title, Location: p.Location, Notes: p.Notes, URL: p.URL, Alarms: p.AlarmMinutes}
	if p.AllDay != nil {
		ch.When = &ics.When{AllDay: *p.AllDay, Zone: k.loc}
		if *p.AllDay {
			ch.When.Start, ch.When.End = p.FirstDay.Start(k.loc), p.LastDay.Start(k.loc)
		} else {
			ch.When.Start, ch.When.End = *p.Start, *p.End
		}
	}
	if r := p.Repeat; r != nil {
		ch.Rule = &ics.Rule{Freq: freqs[r.Every], Interval: r.Interval, Count: r.Count}
		for _, d := range r.Days {
			ch.Rule.Days = append(ch.Rule.Days, weekdays[d])
		}
		if r.Until != "" {
			ch.Rule.Last = apple.Day(r.Until).Start(k.loc)
		}
	}
	return ch
}

func (s *Service) CreateEvent(ctx context.Context, account string, p apple.EventDraft) (apple.Event, error) {
	return ask(ctx, s, account, func(k call) (apple.Event, error) {
		cal, err := k.target(p.Calendar)
		if err != nil {
			return apple.Event{}, err
		}
		base, err := url.Parse(cal.URL)
		if err != nil {
			return apple.Event{}, errNoDAV
		}
		uid := ics.NewUID()
		o := object{at: base.JoinPath(uid + ".ics"), data: ics.Create(uid, k.change(p), s.Now())}
		err = k.c.put(ctx, o.at, o.data, "")
		if errors.Is(err, errNotFound) || errors.Is(err, errChanged) {
			return apple.Event{}, no("%s does not have the calendar %q any more, so nothing was added. Tell the user.", k.a.Name, cal.Name)
		}
		if err != nil {
			return apple.Event{}, err
		}
		return k.after(ctx, spot{cal: cal, o: o}), nil
	})
}

func (k call) target(name string) (Calendar, error) {
	l, err := k.named(name)
	if err != nil {
		return Calendar{}, err
	}
	cal, ok := account{Calendars: l, Default: k.a.Default}.standard()
	if !ok {
		return cal, no("%s has no calendar here that can be changed. Tell the user.", k.a.Name)
	}
	return cal, nil
}

func (k call) after(ctx context.Context, at spot) apple.Event {
	if got, err := k.c.get(ctx, at.o.at); err == nil {
		at.o = got
	}
	if e, err := k.date(at); err == nil {
		return e
	}
	_, l, _ := ics.Parse(at.o.data, firstOfAll, lastOfAll, k.loc)
	if len(l) == 0 {
		return apple.Event{}
	}
	return k.event(at.cal, at.o, l[0])
}

func (k call) changeable(ctx context.Context, p apple.EventDraft) (spot, error) {
	at, err := k.find(ctx, p.ID)
	if err != nil {
		return at, err
	}
	if p.Version != "" && at.o.tag != "" && strings.TrimPrefix(p.Version, "W/") != strings.TrimPrefix(at.o.tag, "W/") {
		return at, errChanged
	}
	e, err := k.date(at)
	if err == nil && e.ReadOnly {
		err = errRefused
	}
	return at, err
}

func (s *Service) UpdateEvent(ctx context.Context, account string, p apple.EventDraft) (apple.Event, error) {
	return ask(ctx, s, account, func(k call) (apple.Event, error) {
		at, err := k.changeable(ctx, p)
		if err != nil {
			return apple.Event{}, err
		}
		uid := ics.NewUID()
		data, next, err := ics.Update(at.o.data, at.instance, p.Scope == "future", k.change(p), uid, k.loc, s.Now())
		if err != nil {
			return apple.Event{}, err
		}
		if next == "" {
			if err := k.c.put(ctx, at.o.at, data, at.o.tag); err != nil {
				return apple.Event{}, err
			}
			at.o = object{at: at.o.at, data: data}
			return k.after(ctx, at), nil
		}
		later := object{at: at.o.at.JoinPath("..", uid+".ics"), data: next}
		if err := k.split(ctx, at, data, later); err != nil {
			return apple.Event{}, err
		}
		at.o = later
		return k.after(ctx, at), nil
	})
}

type twice struct{ err error }

func (t twice) Error() string { return t.err.Error() }
func (t twice) Unwrap() error { return t.err }

func (k call) split(ctx context.Context, at spot, old string, later object) error {
	ctx = context.WithoutCancel(ctx)
	if err := k.c.put(ctx, later.at, later.data, ""); err != nil {
		if u, open := errors.AsType[unsure](err); open && k.takeBack(ctx, later) {
			return u.err
		}
		return err
	}
	err := k.shorten(ctx, at, old)
	if err == nil {
		return nil
	}
	if _, open := errors.AsType[unsure](err); !open && k.takeBack(ctx, later) {
		return err
	}
	return twice{err}
}

func (k call) takeBack(ctx context.Context, o object) bool {
	err := k.c.remove(ctx, o.at, "")
	if err == nil || errors.Is(err, errNotFound) {
		return true
	}
	k.s.Log.Warn("calendars: a new series could not be removed again", "account", k.a.ID, "err", err)
	return false
}

func (k call) shorten(ctx context.Context, at spot, data string) error {
	first := k.c.put(ctx, at.o.at, data, at.o.tag)
	if _, open := errors.AsType[unsure](first); !open {
		return first
	}
	again := k.c.put(ctx, at.o.at, data, at.o.tag)
	if again == nil {
		return nil
	}
	if !errors.Is(again, errChanged) {
		return first
	}
	now, err := k.c.get(ctx, at.o.at)
	if err != nil {
		return first
	}
	switch _, err = k.date(spot{at.cal, now, at.instance}); {
	case errors.Is(err, ics.ErrNoDate):
		return nil
	case err == nil:
		return errChanged
	}
	return first
}

func (s *Service) DeleteEvent(ctx context.Context, account string, p apple.EventDraft) error {
	_, err := ask(ctx, s, account, func(k call) (struct{}, error) {
		at, err := k.changeable(ctx, p)
		if err != nil {
			return struct{}{}, err
		}
		data, err := ics.Delete(at.o.data, at.instance, p.Scope == "future", k.loc, s.Now())
		switch {
		case err != nil:
		case data == "":
			err = k.c.remove(ctx, at.o.at, at.o.tag)
		default:
			err = k.c.put(ctx, at.o.at, data, at.o.tag)
		}
		return struct{}{}, err
	})
	return err
}
