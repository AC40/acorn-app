package apple

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"acorn/internal/appevents"
	"acorn/internal/domain"
	"acorn/internal/tools"
)

// Appointments returns the dates in the user's calendars from now to until,
// for a trigger of a bot's routine, apart for each place that answered. The
// bot must have been given the calendar. No approval card is made: the user
// has set the trigger up.
func (s *Service) Appointments(ctx context.Context, botID string, until time.Time) ([]appevents.PlaceDates, error) {
	grants, err := s.grants(ctx, botID)
	if err != nil {
		return nil, err
	}
	accounts, err := s.accounts(ctx, botID)
	if err != nil {
		return nil, err
	}
	if !slices.Contains(grants, Calendar) && len(accounts) == 0 {
		return nil, errorf("This bot may not use the calendar. Allow it in the settings of the bot, under Access.")
	}
	return s.dates(ctx, request{call: tools.Call{Session: domain.ChatSession(botID)}}, until)
}

// UserAppointments is Appointments for Acorn itself: the list of calls that
// the user sees. No bot gets them. It reads the best device; the calendar
// accounts are apart, see AccountAppointments.
func (s *Service) UserAppointments(ctx context.Context, until time.Time) (deviceID, deviceName string, out []appevents.Appointment, err error) {
	l, err := s.dates(ctx, request{appleOnly: true}, until)
	if err != nil {
		return "", "", nil, err
	}
	if d, err := s.Store.Device(ctx, l[0].Place); err == nil {
		deviceName = d.Name
	}
	return l[0].Place, deviceName, l[0].Dates, nil
}

// AccountAppointments is UserAppointments for one calendar account.
func (s *Service) AccountAppointments(ctx context.Context, accountID string, until time.Time) ([]appevents.Appointment, error) {
	l, err := s.dates(ctx, request{device: accountPrefix + accountID}, until)
	if err != nil {
		return nil, err
	}
	return l[0].Dates, nil
}

// dates reads the places that a request goes to. At least one answered when
// there is no error.
func (s *Service) dates(ctx context.Context, r request, until time.Time) ([]appevents.PlaceDates, error) {
	loc := s.loc(ctx)
	now := s.Now()
	sp := span{from: now, to: until, firstDay: DayOf(now.In(loc)), lastDay: DayOf(until.In(loc))}
	l, _, err := s.eventsOf(ctx, r, sp.query(loc))
	if m, ok := errors.AsType[Error](err); ok {
		return nil, errors.New(m.forUser())
	}
	if err != nil {
		return nil, err
	}
	out := make([]appevents.PlaceDates, len(l))
	for i, a := range l {
		out[i].Place = a.d.ID
	}
	eachEvent(l, func(i int, e Event, twin bool) {
		a := e.appointment(loc)
		a.Twin = twin
		out[i].Dates = append(out[i].Dates, a)
	})
	return out, nil
}

func (e Event) appointment(loc *time.Location) appevents.Appointment {
	a := appevents.Appointment{ID: e.ID, Series: e.Series, Title: e.Title, Calendar: e.Calendar, Place: e.Location, Notes: domain.Truncate(e.Notes, 4000), URL: e.URL,
		Organizer: e.Organizer, Start: e.Start, End: e.End, AllDay: e.AllDay, When: e.when(loc),
		MyAnswer: e.MyAnswer, Cancelled: e.Status == "cancelled"}
	if e.AllDay { // a day, not a moment: midnight where the user is
		a.Start, a.End = e.FirstDay.Start(loc), e.LastDay.Start(loc)
	}
	for _, p := range e.Attendees {
		if n := strings.TrimSpace(p.Name); n != "" {
			a.People = append(a.People, n)
		} else if p.Email != "" {
			a.People = append(a.People, p.Email)
		}
		for _, v := range []string{p.Name, p.Email} {
			if v != "" {
				a.Attendees = append(a.Attendees, v)
			}
		}
	}
	return a
}
