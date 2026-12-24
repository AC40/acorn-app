package apple

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"acorn/internal/appevents"
	"acorn/internal/tools"
)

// Appointments returns the dates in the user's calendars from now to until,
// for a trigger of a bot's routine, and the id of the device that answered.
// The bot must have been given the calendar. No approval card is made: the
// user has set the trigger up.
func (s *Service) Appointments(ctx context.Context, botID string, until time.Time) (deviceID string, out []appevents.Appointment, err error) {
	if !slices.Contains(s.Grants(ctx, botID), Calendar) {
		return "", nil, errorf("This bot may not use the calendar. Allow it in the settings of the bot, under Apple Data.")
	}
	return s.dates(ctx, botID, until)
}

// UserAppointments is Appointments for Acorn itself: the list of calls that
// the user sees. No bot gets them.
func (s *Service) UserAppointments(ctx context.Context, until time.Time) (deviceID, deviceName string, out []appevents.Appointment, err error) {
	deviceID, out, err = s.dates(ctx, "", until)
	if err != nil {
		return "", "", nil, err
	}
	if d, err := s.Store.Device(ctx, deviceID); err == nil {
		deviceName = d.Name
	}
	return deviceID, deviceName, out, nil
}

func (s *Service) dates(ctx context.Context, botID string, until time.Time) (deviceID string, out []appevents.Appointment, err error) {
	loc := s.loc(ctx)
	now := s.Now()
	sp := span{from: now, to: until, firstDay: now.In(loc).Format(time.DateOnly), lastDay: until.In(loc).Format(time.DateOnly)}
	p := sp.params(loc)
	p["query"], p["calendar"], p["limit"] = "", "", 200
	cursor := ""
	for range 20 { // 4000 dates
		var page eventPage
		d, err := s.askPage(ctx, request{call: tools.Call{BotID: botID}, kind: Calendar, action: "calendar_events", params: p}, cursor, &page)
		if err != nil {
			return "", nil, forUser(err)
		}
		deviceID = d.ID
		for _, e := range page.Items {
			out = append(out, e.appointment(loc))
		}
		if page.Next == "" {
			return deviceID, out, nil
		}
		cursor = nextCursor(d, page.Next)
	}
	return deviceID, out, nil
}

// forUser turns an error written for a bot into one for the user.
func forUser(err error) error {
	var m modelError
	if !errors.As(err, &m) {
		return err
	}
	msg := toUser.Replace(m.msg)
	for _, s := range []string{"open ", "on ", "unlock ", "wake "} {
		msg = strings.ReplaceAll(msg, "\x00"+s, strings.ToUpper(s[:1])+s[1:])
	}
	return modelError{strings.TrimSpace(strings.ReplaceAll(msg, "\x00", ""))}
}

var toUser = strings.NewReplacer("Tell the user this.", "", "Tell the user: ", "\x00", "Tell the user to update", "Update",
	", and say when it is open", "", " Then try again.", "", " Do not try again before they did.", "", " Do not try again before the user did this.", "",
	" The user turns it on", " Turn it on")

func (e wireEvent) appointment(loc *time.Location) appevents.Appointment {
	a := appevents.Appointment{ID: e.ID, Title: e.Title, Calendar: e.Calendar, Place: e.Location, Notes: clip(e.Notes, 4000), URL: e.URL,
		Organizer: e.Organizer, Start: e.Start, End: e.End, AllDay: e.AllDay, When: e.when(loc),
		MyAnswer: e.MyAnswer, Cancelled: e.Status == "cancelled"}
	if e.AllDay { // a day, not a moment: midnight where the user is
		a.Start, _ = time.ParseInLocation(time.DateOnly, e.FirstDay, loc)
		a.End, _ = time.ParseInLocation(time.DateOnly, e.LastDay, loc)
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
