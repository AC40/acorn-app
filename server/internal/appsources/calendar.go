package appsources

import (
	"cmp"
	"context"
	"slices"
	"time"

	"acorn/internal/appevents"
	"acorn/internal/domain"
)

type calendar struct{ *Service }

func (cal calendar) check(c domain.EventConfig, keep *domain.EventConfig) error {
	keep.AccountID = "" // the calendars of the user's devices need none
	if slices.Contains(c.Events, "event.starts_soon") {
		keep.LeadMinutes = cmp.Or(c.LeadMinutes, 15)
		if keep.LeadMinutes < 5 || keep.LeadMinutes > 24*60 {
			return invalid("\"starts soon\" can be 5 minutes to 24 hours before the start")
		}
	}
	return nil
}

func (cal calendar) read(ctx context.Context, botID string, c domain.EventConfig, _ *memory, now time.Time) (takeFunc, time.Duration, error) {
	until := now.Add(appevents.CalendarWindow)
	places, err := cal.Calendars.Appointments(ctx, botID, until)
	if err != nil {
		return nil, 0, err
	}
	lead := time.Duration(c.LeadMinutes) * time.Minute
	next := Every(c)
	if lead > 0 {
		for _, a := range allDates(places) { // be there when the next one is due
			if d := a.Start.Add(-lead).Sub(now); !a.AllDay && d > 0 && d < next {
				next = d + time.Second
			}
		}
	}
	return func(m *memory, now time.Time) []appevents.Event {
		var out []appevents.Event
		for _, p := range places {
			out = append(out, m.Calendar.Take(p.Place, p.Dates, now, until, lead)...)
		}
		return out
	}, next, nil
}

func (cal calendar) sample(ctx context.Context, botID string, c domain.EventConfig, now time.Time) ([]appevents.Event, string, error) {
	places, err := cal.Calendars.Appointments(ctx, botID, now.Add(14*24*time.Hour))
	return appevents.Preview(allDates(places), c.Events[0]), "the next 14 days", err // the next one first
}

// allDates are the dates of all places, each once, by time.
func allDates(places []appevents.PlaceDates) (out []appevents.Appointment) {
	for _, p := range places {
		for _, a := range p.Dates {
			if !a.Twin {
				out = append(out, a)
			}
		}
	}
	slices.SortStableFunc(out, func(a, b appevents.Appointment) int { return a.Start.Compare(b.Start) })
	return out
}
