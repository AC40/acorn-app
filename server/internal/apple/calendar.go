package apple

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"acorn/internal/domain"
	"acorn/internal/tools"
)

// Event is an event as a device sends it, or an account gives it. Times are
// UTC; an all-day event has days instead, because it has no time zone.
type Event struct {
	ID           string     `json:"id"`
	Title        string     `json:"title"`
	Start        time.Time  `json:"start"`
	End          time.Time  `json:"end"`
	AllDay       bool       `json:"allDay"`
	FirstDay     Day        `json:"firstDay"`
	LastDay      Day        `json:"lastDay"`
	Calendar     string     `json:"calendar"`
	Location     string     `json:"location"`
	Notes        string     `json:"notes"`
	URL          string     `json:"url"`
	Organizer    string     `json:"organizer"`
	Attendees    []Attendee `json:"attendees"`
	MyAnswer     string     `json:"myAnswer"`
	Repeats      string     `json:"repeats"`
	Status       string     `json:"status"`
	Free         bool       `json:"free"`
	ReadOnly     bool       `json:"readOnly"`
	FromOthers   bool       `json:"fromOthers"`
	AlarmMinutes []int      `json:"alarmMinutes"`
	// Version marks what was read. Only an account sends it, and it gets it
	// back with a change: the change is refused when the event is another now.
	Version string `json:"version"`
	// Series is the same for all dates of a repeating event. Only an account
	// gives it, and only for such an event.
	Series string `json:"-"`

	from *Device // where it was read, in a list from more than one place
}

// UnmarshalJSON refuses an all-day event without its days: everything after
// it works with them.
func (e *Event) UnmarshalJSON(raw []byte) error {
	type plain Event
	if err := json.Unmarshal(raw, (*plain)(e)); err != nil {
		return err
	}
	if e.AllDay && (e.FirstDay == "" || e.LastDay == "") {
		return errors.New("an all-day event without its days")
	}
	return nil
}

// Attendee is a person who is invited.
type Attendee struct {
	Name   string `json:"name,omitempty"`
	Email  string `json:"email,omitempty"`
	Answer string `json:"answer,omitempty"`
}

// eventRow is an event as the model sees it.
type eventRow struct {
	ID        string     `json:"id"`
	Day       string     `json:"day"`
	Start     string     `json:"start"`
	End       string     `json:"end"`
	AllDay    bool       `json:"allDay,omitempty"`
	Title     string     `json:"title"`
	Calendar  string     `json:"calendar,omitempty"`
	Location  string     `json:"location,omitempty"`
	Repeats   string     `json:"repeats,omitempty"`
	MyAnswer  string     `json:"myAnswer,omitempty"`
	Status    string     `json:"status,omitempty"`
	Free      bool       `json:"showsAsFree,omitempty"`
	ReadOnly  bool       `json:"readOnly,omitempty"`
	Organizer string     `json:"organizer,omitempty"`
	Attendees []Attendee `json:"attendees,omitempty"`
	URL       string     `json:"url,omitempty"`
	Alarms    []int      `json:"alarmMinutesBefore,omitempty"`
	Notes     string     `json:"notes,omitempty"`
	HasNotes  bool       `json:"hasNotes,omitempty"`
}

func (e Event) row(d Device, loc *time.Location, full bool) eventRow {
	if e.from != nil {
		d = *e.from
	}
	r := eventRow{ID: tagID(d, e.ID), Title: e.Title, AllDay: e.AllDay, Calendar: e.Calendar, Location: domain.Truncate(e.Location, 200), Repeats: e.Repeats,
		MyAnswer: e.MyAnswer, Status: e.Status, Free: e.Free, ReadOnly: e.ReadOnly}
	if e.AllDay {
		r.Start, r.End = string(e.FirstDay), string(e.LastDay)
	} else {
		r.Start, r.End = local(e.Start, loc), local(e.End, loc)
	}
	r.Day = weekday(r.Start)
	if full {
		r.Location, r.Organizer, r.Attendees, r.URL, r.Alarms, r.Notes = e.Location, e.Organizer, e.Attendees, e.URL, e.AlarmMinutes, domain.Truncate(e.Notes, 20000)
	} else {
		r.HasNotes = e.Notes != ""
	}
	return r
}

// when is the time of an event for people.
func (e Event) when(loc *time.Location) string {
	if e.AllDay {
		if e.FirstDay == e.LastDay {
			return e.FirstDay.forPeople() + ", all day"
		}
		return e.FirstDay.forPeople() + " to " + e.LastDay.forPeople() + ", all day"
	}
	a, b := e.Start.In(loc), e.End.In(loc)
	end := b.Format(timeText)
	if DayOf(a) == DayOf(b) {
		end = b.Format("15:04")
	}
	return fmt.Sprintf("%s to %s (%s)", a.Format(timeText), end, loc)
}

// EventDraft is what a device or an account gets to add or change an event. A field that is
// missing stays as it is, an empty text removes it.
type EventDraft struct {
	target
	Title        *string    `json:"title,omitempty"`
	AllDay       *bool      `json:"allDay,omitempty"`
	FirstDay     Day        `json:"firstDay,omitempty"`
	LastDay      Day        `json:"lastDay,omitempty"`
	Start        *time.Time `json:"start,omitempty"`
	End          *time.Time `json:"end,omitempty"`
	TimeZone     string     `json:"timeZone,omitempty"`
	Calendar     string     `json:"calendar,omitempty"`
	Location     *string    `json:"location,omitempty"`
	URL          *string    `json:"url,omitempty"`
	Notes        *string    `json:"notes,omitempty"`
	AlarmMinutes *[]int     `json:"alarmMinutes,omitempty"`
	Repeat       *Repeat    `json:"repeat,omitempty"`
	Scope        string     `json:"scope,omitempty"` // for a change
	Version      string     `json:"version,omitempty"`
}

func (p *EventDraft) setTime(e Event, loc *time.Location) {
	p.AllDay = &e.AllDay
	if e.AllDay {
		p.FirstDay, p.LastDay = e.FirstDay, e.LastDay
		return
	}
	start, end := e.Start.UTC(), e.End.UTC()
	p.Start, p.End, p.TimeZone = &start, &end, loc.String()
}

// Repeat is how something repeats, as the model gives it and as the device
// gets it.
type Repeat struct {
	Every    string   `json:"every"`
	Interval int      `json:"interval,omitempty"`
	Days     []string `json:"days,omitempty"`
	Until    string   `json:"until,omitempty"`
	Count    int      `json:"count,omitempty"`
}

func repeatSchema() tools.Props {
	return tools.Props{"type": "object", "additionalProperties": false, "required": []string{"every"}, "description": "Make it repeat.",
		"properties": tools.Props{"every": tools.Enum("Unit.", "day", "week", "month", "year"), "interval": tools.Int("Every n units (default 1)."),
			"days":  tools.Props{"type": "array", "items": tools.Props{"type": "string", "enum": weekdays}, "description": "Weekdays, for every: week."},
			"until": tools.Str("Last day, 2026-12-31."), "count": tools.Int("Or: number of times.")}}
}

var weekdays = []string{"mon", "tue", "wed", "thu", "fri", "sat", "sun"}

// EventQuery is a range of the calendar. To is not part of it, but ToDay is:
// the days name the same range for events of whole days.
type EventQuery struct {
	From     time.Time `json:"from"`
	To       time.Time `json:"to"`
	FromDay  Day       `json:"fromDay"`
	ToDay    Day       `json:"toDay"`
	TimeZone string    `json:"timeZone"`
	Query    string    `json:"query,omitempty"`
	Calendar string    `json:"calendar,omitempty"`
	// A device answers in pages; an account gives all at once.
	Limit  int    `json:"limit"`
	Cursor string `json:"cursor,omitempty"`
}

// check validates the rule, fills in the interval and describes the rule for
// people.
func (r *Repeat) check() (string, error) {
	if !slices.Contains([]string{"day", "week", "month", "year"}, r.Every) {
		return "", errorf("repeat.every must be day, week, month or year.")
	}
	r.Interval = max(r.Interval, 1)
	text := "every " + r.Every
	if r.Interval > 1 {
		text = fmt.Sprintf("every %d %ss", r.Interval, r.Every)
	}
	if len(r.Days) > 0 {
		if r.Every != "week" {
			return "", errorf("repeat.days works only with every: week.")
		}
		for _, d := range r.Days {
			if !slices.Contains(weekdays, d) {
				return "", errorf("repeat.days: %q is not one of mon, tue, wed, thu, fri, sat, sun.", d)
			}
		}
		text += " on " + strings.Join(r.Days, ", ")
	}
	switch {
	case r.Until != "" && r.Count > 0:
		return "", errorf("Give repeat.until or repeat.count, not both.")
	case r.Until != "":
		if _, err := time.Parse(time.DateOnly, r.Until); err != nil {
			return "", errorf("repeat.until must be a day such as 2026-12-31.")
		}
		text += " until " + r.Until
	case r.Count > 0:
		text += fmt.Sprintf(", %d times", r.Count)
	}
	return text, nil
}

type eventArgs struct {
	ID           string  `json:"id"`
	Title        *string `json:"title"`
	Start        string  `json:"start"`
	End          string  `json:"end"`
	Calendar     string  `json:"calendar"`
	Location     *string `json:"location"`
	Notes        *string `json:"notes"`
	URL          *string `json:"url"`
	AlarmMinutes *[]int  `json:"alarmMinutesBefore"`
	Repeat       *Repeat `json:"repeat"`
	Scope        string  `json:"scope"`
	Device       string  `json:"device"`
}

const calendarDeviceHelp = "Name of the user's device or calendar account to ask (default: the best one, together with all calendar accounts)."

const eventCalendarHelp = "Name of the calendar (calendar_list shows them). Default: the user's default calendar."

func eventProps() tools.Props {
	return tools.Props{
		"title": tools.Str("Title."), "start": tools.Str("2026-03-05T14:00 in the user's time zone, or only a day (2026-03-05) for an all-day event."),
		"end":      tools.Str("End time, or for an all-day event the last day (it is part of the event). Default: one hour, or the same day."),
		"location": tools.Str("Place."), "notes": tools.Str("Notes."), "url": tools.Str("Link."),
		"alarmMinutesBefore": tools.Props{"type": "array", "items": tools.Props{"type": "integer"}, "description": "Alerts, in minutes before the start."},
	}
}

func scopeProp() tools.Props {
	return tools.Enum("For a repeating event: this (default) or future (this one and all after it).", "this", "future")
}

// times reads start and end into an event that has nothing else. cur is the
// event as it is on the device, nil for a new one: its start is used when only
// the end is given, and its length stays when only the start is given.
func (a eventArgs) times(loc *time.Location, cur *Event) (Event, error) {
	if a.Start == "" {
		switch {
		case cur == nil:
			return Event{}, errorf("start is missing.")
		case cur.AllDay:
			a.Start = string(cur.FirstDay)
		default:
			a.Start = local(cur.Start, loc)
		}
	}
	start, err := parseMoment("start", a.Start, loc)
	if err != nil {
		return Event{}, err
	}
	var end moment
	if a.End != "" {
		if end, err = parseMoment("end", a.End, loc); err != nil {
			return Event{}, err
		}
		if end.dayOnly != start.dayOnly {
			return Event{}, errorf("One of start and end is a day and the other a time. Give both as days (all-day event) or both as times.")
		}
	}
	if start.dayOnly {
		e := Event{AllDay: true, FirstDay: DayOf(start.at), LastDay: DayOf(start.at)}
		if a.End != "" {
			e.LastDay = DayOf(end.at)
		} else if cur != nil && cur.AllDay {
			length := cur.LastDay.Start(time.UTC).Sub(cur.FirstDay.Start(time.UTC))
			e.LastDay = DayOf(e.FirstDay.Start(time.UTC).Add(length))
		}
		if e.LastDay < e.FirstDay {
			return Event{}, errorf("The event ends (%s) before it starts (%s).", e.LastDay, e.FirstDay)
		}
		return e, nil
	}
	e := Event{Start: start.at, End: start.at.Add(time.Hour)}
	if a.End != "" {
		e.End = end.at
	} else if cur != nil && !cur.AllDay {
		e.End = start.at.Add(cur.End.Sub(cur.Start))
	}
	if !e.End.After(e.Start) {
		return Event{}, errorf("The event ends (%s) before it starts (%s).", local(e.End, loc), local(e.Start, loc))
	}
	return e, nil
}

// others adds the plain fields and describes them for the card.
func (a eventArgs) others(p *EventDraft) []string {
	p.Location, p.URL, p.AlarmMinutes, p.Notes = a.Location, a.URL, a.AlarmMinutes, a.Notes
	var lines []string
	text := func(label string, v *string) {
		if v != nil {
			lines = append(lines, label+": "+cmp.Or(*v, "(removed)"))
		}
	}
	text("Place", a.Location)
	text("Link", a.URL)
	if a.AlarmMinutes != nil {
		var ts []string
		for _, m := range *a.AlarmMinutes {
			ts = append(ts, fmt.Sprintf("%d min before", m))
		}
		lines = append(lines, "Alerts: "+orNone(ts))
	}
	text("Notes", a.Notes)
	return lines
}

func (s *Service) calendarTools() []tools.Tool {
	create := eventProps()
	create["calendar"], create["repeat"], create["device"] = tools.Str(eventCalendarHelp), repeatSchema(), tools.Str(calendarDeviceHelp)
	update := eventProps()
	update["id"], update["scope"], update["repeat"] = tools.Str("Event id."), scopeProp(), repeatSchema()
	return []tools.Tool{
		tool(s, "calendar_list", "List calendars", "List the user's calendars.", reads, tools.Kept, tools.Schema(tools.Props{"device": tools.Str(calendarDeviceHelp)}), s.calendarList),
		tool(s, "calendar_events", "Read the calendar", "List events between two dates, soonest first, repeating events as single dates. An all-day event has days as start and end (the end day is part of it).",
			reads, tools.Kept, tools.Schema(tools.Props{"from": tools.Str("First day or time (default: today)."), "to": tools.Str("Last day (included) or time (default: 7 days after from; at most 366 days)."),
				"query": tools.Str("Only events with this text in the title, place, notes or people."), "calendar": tools.Str("Only this calendar (name)."),
				"limit": tools.Int("Default 50, at most 200."), "cursor": tools.Str(cursorHelp), "device": tools.Str(calendarDeviceHelp)}), s.calendarEvents),
		tool(s, "calendar_event_read", "Read an event", "Read one event with notes, people and alerts.", reads, tools.Kept, tools.Schema(tools.Props{"id": tools.Str("Event id.")}, "id"), s.calendarRead),
		tool(s, "calendar_free", "Find free time", "Find times when the user has no event, between two dates.",
			reads, tools.Kept, tools.Schema(tools.Props{"from": tools.Str("First day or time (default: now)."), "to": tools.Str("Last day (default: 7 days after from; at most 62 days)."), "minutes": tools.Int("Shortest useful length (default 30)."),
				"dayStart": tools.Str("Earliest time of day, default 09:00."), "dayEnd": tools.Str("Latest time of day, default 18:00."), "weekends": tools.Flag("Also Saturday and Sunday."), "device": tools.Str(calendarDeviceHelp)}), s.calendarFree),
		tool(s, "calendar_event_create", "Add an event", "Add an event to the user's calendar. It cannot invite people.", changes, tools.Kept, tools.Schema(create, "title", "start"), s.calendarCreate),
		tool(s, "calendar_event_update", "Change an event", "Change an event. Fields you leave out stay as they are; an empty text removes a field. When only start changes, the length stays.", changes, tools.Kept, tools.Schema(update, "id"), s.calendarUpdate),
		tool(s, "calendar_event_delete", "Delete an event", "Delete an event. The user is always asked.", deletes, tools.Kept, tools.Schema(tools.Props{"id": tools.Str("Event id."), "scope": scopeProp()}, "id"), s.calendarDelete),
	}
}

func (s *Service) calendarList(ctx context.Context, call tools.Call, a struct{ Device string }) (tools.Result, error) {
	d, rows, notRead, err := s.calendarRows(ctx, request{call: call, device: a.Device})
	if err != nil {
		return tools.Result{}, err
	}
	return tools.Text(tools.Table(readFrom(tools.Props{}, d, notRead), "calendars", rows, "")), nil
}

func (s *Service) calendarEvents(ctx context.Context, call tools.Call, a struct {
	From, To, Query, Calendar, Cursor, Device string
	Limit                                     int
}) (tools.Result, error) {
	loc := s.loc(ctx)
	sp, err := parseSpan(a.From, a.To, s.Now(), loc, 7, 366, true)
	if err != nil {
		return tools.Result{}, err
	}
	q := sp.query(loc)
	q.Query, q.Calendar = a.Query, a.Calendar
	got, next, err := s.eventPage(ctx, q, a.Cursor, limitOr(a.Limit, 50, 200), request{call: call, device: a.Device})
	if err != nil {
		return tools.Result{}, err
	}
	rows, others := make([]eventRow, len(got.events)), false
	for i, e := range got.events {
		rows[i] = e.row(got.d, loc, false)
		others = others || e.FromOthers
	}
	text := tools.Table(readFrom(tools.Props{"timeZone": loc.String(), "from": local(sp.from, loc), "to": local(sp.to, loc)}, got.d, got.notRead), "events", rows, next)
	if others {
		return s.fromOthers(ctx, call, Calendar, got.d, text), nil
	}
	return tools.Text(text), nil
}

// readFrom adds to the head of a list where it comes from.
func readFrom(head tools.Props, d Device, notRead []string) tools.Props {
	head["device"] = d.Name
	if len(notRead) > 0 {
		head["notRead"] = notRead
	}
	return head
}

func (s *Service) event(ctx context.Context, call tools.Call, id string) (Device, Event, error) {
	r := request{call: call, kind: Calendar, action: "calendar_event"}
	d, raw, err := s.owner(ctx, id, r)
	if err != nil {
		return Device{}, Event{}, err
	}
	var e Event
	r.params = target{ID: raw}
	r.account = func(ctx context.Context, id string) (err error) { e, err = s.Accounts.Event(ctx, id, raw); return err }
	return d, e, s.askDevice(ctx, d, r, &e)
}

func (s *Service) calendarRead(ctx context.Context, call tools.Call, a struct{ ID string }) (tools.Result, error) {
	d, e, err := s.event(ctx, call, a.ID)
	if err != nil {
		return tools.Result{}, err
	}
	loc := s.loc(ctx)
	text := tools.Compact(struct {
		eventRow
		TimeZone string `json:"timeZone"`
	}{e.row(d, loc, true), loc.String()})
	if e.FromOthers {
		return s.fromOthers(ctx, call, Calendar, d, text), nil
	}
	return tools.Text(text), nil
}

func (s *Service) calendarCreate(ctx context.Context, call tools.Call, a eventArgs) (tools.Result, error) {
	loc := s.loc(ctx)
	if a.Title == nil || strings.TrimSpace(*a.Title) == "" {
		return tools.Result{}, errorf("title is missing.")
	}
	w, err := a.times(loc, nil)
	if err != nil {
		return tools.Result{}, err
	}
	p := EventDraft{Title: a.Title, Calendar: a.Calendar, Repeat: a.Repeat}
	p.setTime(w, loc)
	lines := []string{*a.Title, w.when(loc)}
	if a.Repeat != nil {
		text, err := a.Repeat.check()
		if err != nil {
			return tools.Result{}, err
		}
		lines = append(lines, "Repeats: "+text)
	}
	if a.Calendar != "" {
		lines = append(lines, "Calendar: "+a.Calendar)
	}
	lines = append(lines, a.others(&p)...)
	r := request{call: call, kind: Calendar, action: "calendar_event_create", params: p, device: a.Device}
	place, err := s.placeFor(ctx, r, a.Calendar)
	if err != nil {
		return tools.Result{}, err
	}
	if r.device = place.ID; isAccount(place) {
		lines = append(lines, "Account: "+place.Name)
	}
	var e Event
	r.account = func(ctx context.Context, id string) (err error) {
		e, err = s.Accounts.CreateEvent(ctx, id, p)
		return err
	}
	d, err := s.create(ctx, r,
		card{title: "Add to the calendar: " + domain.Truncate(*a.Title, 80), preview: strings.Join(lines, "\n")}, &e)
	if err != nil {
		return tools.Result{}, err
	}
	return tools.Text("Added. " + tools.Compact(e.row(d, loc, true))), nil
}

func checkScope(scope string) (string, error) {
	switch scope {
	case "":
		return "this", nil
	case "this", "future":
		return scope, nil
	}
	return "", errorf("scope must be this or future.")
}

func readOnlyEvent(e Event) error {
	return errorf("This event is in the calendar %q, which cannot be changed (a subscription, or an invitation that belongs to somebody else). Tell the user.", e.Calendar)
}

func (s *Service) calendarUpdate(ctx context.Context, call tools.Call, a eventArgs) (tools.Result, error) {
	loc := s.loc(ctx)
	scope, err := checkScope(a.Scope)
	if err != nil {
		return tools.Result{}, err
	}
	from, cur, err := s.event(ctx, call, a.ID)
	if err != nil {
		return tools.Result{}, err
	}
	if cur.ReadOnly {
		return tools.Result{}, readOnlyEvent(cur)
	}
	p := EventDraft{Title: a.Title, Repeat: a.Repeat}
	lines := []string{"Now: " + cur.Title + ", " + cur.when(loc)}
	if a.Title != nil {
		if strings.TrimSpace(*a.Title) == "" {
			return tools.Result{}, errorf("The title cannot be empty.")
		}
		lines = append(lines, "New title: "+*a.Title)
	}
	if a.Start != "" || a.End != "" {
		w, err := a.times(loc, &cur)
		if err != nil {
			return tools.Result{}, err
		}
		p.setTime(w, loc)
		lines = append(lines, "New time: "+w.when(loc))
	}
	if a.Repeat != nil {
		text, err := a.Repeat.check()
		if err != nil {
			return tools.Result{}, err
		}
		scope = "future"
		lines = append(lines, "Repeats: "+text)
	}
	lines = append(lines, a.others(&p)...)
	if p == (EventDraft{}) {
		return tools.Result{}, errorf("Nothing to change: give at least one field besides id.")
	}
	p.Scope = scope
	if cur.Repeats != "" {
		lines = append(lines, "Applies to: "+scopeText(scope))
	}
	if isAccount(from) {
		p.Version = cur.Version
		if len(cur.Attendees) > 0 { // the server writes to them, a Mac asks
			lines = append(lines, invited(len(cur.Attendees)))
		}
	}
	var e Event
	r := request{call: call, kind: Calendar, action: "calendar_event_update",
		account: func(ctx context.Context, id string) (err error) {
			e, err = s.Accounts.UpdateEvent(ctx, id, p)
			return err
		}}
	d, err := s.change(ctx, a.ID, &p, r,
		card{title: "Change the event: " + domain.Truncate(cur.Title, 80), preview: strings.Join(lines, "\n")}, &e)
	if err != nil {
		return tools.Result{}, err
	}
	text := "Changed. " + tools.Compact(e.row(d, loc, true))
	if e.FromOthers {
		return s.fromOthers(ctx, call, Calendar, d, text), nil
	}
	return tools.Text(text), nil
}

func invited(n int) string {
	if n == 1 {
		return "1 person is invited; the calendar can tell them."
	}
	return fmt.Sprintf("%d people are invited; the calendar can tell them.", n)
}

func scopeText(scope string) string {
	if scope == "future" {
		return "this and all following dates"
	}
	return "this date only"
}

func (s *Service) calendarDelete(ctx context.Context, call tools.Call, a eventArgs) (tools.Result, error) {
	loc := s.loc(ctx)
	scope, err := checkScope(a.Scope)
	if err != nil {
		return tools.Result{}, err
	}
	from, cur, err := s.event(ctx, call, a.ID)
	if err != nil {
		return tools.Result{}, err
	}
	if cur.ReadOnly {
		return tools.Result{}, readOnlyEvent(cur)
	}
	lines := []string{cur.when(loc), "Calendar: " + cur.Calendar}
	if cur.Repeats != "" {
		lines = append(lines, "Repeats "+cur.Repeats+". Deletes: "+scopeText(scope))
	}
	if len(cur.Attendees) > 0 {
		lines = append(lines, invited(len(cur.Attendees)))
	}
	p := EventDraft{Scope: scope}
	if isAccount(from) {
		p.Version = cur.Version
	}
	r := request{call: call, kind: Calendar, action: "calendar_event_delete",
		account: func(ctx context.Context, id string) error { return s.Accounts.DeleteEvent(ctx, id, p) }}
	if _, err := s.change(ctx, a.ID, &p, r,
		card{title: "Delete the event: " + domain.Truncate(cur.Title, 80), preview: strings.Join(lines, "\n")}, nil); err != nil {
		return tools.Result{}, err
	}
	return tools.Text("Deleted: " + tools.Compact(cur.Title) + ", " + cur.when(loc) + "."), nil
}

// --- free time ---

func (s *Service) calendarFree(ctx context.Context, call tools.Call, a struct {
	From, To, DayStart, DayEnd, Device string
	Minutes                            int
	Weekends                           bool
}) (tools.Result, error) {
	loc := s.loc(ctx)
	sp, err := parseSpan(a.From, a.To, s.Now(), loc, 7, 62, false)
	if err != nil {
		return tools.Result{}, err
	}
	open, err := clockTime("dayStart", a.DayStart, 9*time.Hour)
	if err != nil {
		return tools.Result{}, err
	}
	shut, err := clockTime("dayEnd", a.DayEnd, 18*time.Hour)
	if err != nil {
		return tools.Result{}, err
	}
	if shut <= open {
		return tools.Result{}, errorf("dayEnd must be after dayStart.")
	}
	got, err := s.allEvents(ctx, request{call: call, device: a.Device}, sp.query(loc))
	if err != nil {
		return tools.Result{}, err
	}
	if got.more {
		return tools.Result{}, errorf("There are too many events in this range. Ask for fewer days.")
	}
	rows := freeTime(got.events, sp, loc, open, shut, time.Duration(limitOr(a.Minutes, 30, 24*60))*time.Minute, a.Weekends)
	return tools.Text(tools.Table(readFrom(tools.Props{"timeZone": loc.String(), "events": len(got.events)}, got.d, got.notRead), "free", rows, "")), nil
}

// found is what was read of a range of the calendar.
type found struct {
	d       Device // all of them together, when several answered
	events  []Event
	notRead []string // the places that did not answer
	more    bool     // there is more, which was left out
}

// eventsIn reads all pages of a range from one place, 50 at most.
func (s *Service) eventsIn(ctx context.Context, r request, q EventQuery) (out found, err error) {
	q.Limit = 200
	var got page[Event]
	if out.d, err = s.ask(ctx, s.reading(r, q, &got, &out.notRead), &got); err != nil {
		return found{}, err
	}
	for pages := 1; ; pages++ {
		out.events = append(out.events, got.Items...)
		if out.more = got.Next != ""; !out.more || pages == 50 {
			return out, nil
		}
		q.Cursor = got.Next
		got = page[Event]{}
		if err := s.askDevice(ctx, out.d, s.reading(r, q, &got, &out.notRead), &got); err != nil {
			return found{}, err
		}
	}
}

// reading is the request for events. An account says in notRead what it left
// out.
func (s *Service) reading(r request, q EventQuery, got *page[Event], notRead *[]string) request {
	r.kind, r.action, r.params = Calendar, "calendar_events", q
	r.account = func(ctx context.Context, id string) (err error) {
		got.Items, *notRead, err = s.Accounts.Events(ctx, id, q)
		return err
	}
	return r
}

func clockTime(name, v string, def time.Duration) (time.Duration, error) {
	if v == "" {
		return def, nil
	}
	if v == "24:00" {
		return 24 * time.Hour, nil
	}
	t, err := time.Parse("15:04", v)
	if err != nil {
		return 0, errorf("%s must be a time of day such as 09:00.", name)
	}
	return time.Duration(t.Hour())*time.Hour + time.Duration(t.Minute())*time.Minute, nil
}

type freeRow struct {
	Day     string `json:"day"`
	Start   string `json:"start"`
	End     string `json:"end"`
	Minutes int    `json:"minutes"`
}

// freeTime returns the gaps between events inside the hours of each day.
// Events that show as free, that the user declined or that are cancelled do
// not count; an all-day event counts only when it shows as busy.
func freeTime(events []Event, sp span, loc *time.Location, open, shut, least time.Duration, weekends bool) []freeRow {
	type busy struct{ from, to time.Time }
	var bs []busy
	for _, e := range events {
		if e.Free || e.MyAnswer == "declined" || e.Status == "cancelled" {
			continue
		}
		if e.AllDay {
			bs = append(bs, busy{e.FirstDay.Start(loc), startOfDay(e.LastDay.Start(loc), 1, loc)})
			continue
		}
		bs = append(bs, busy{e.Start, e.End})
	}
	slices.SortFunc(bs, func(a, b busy) int { return a.from.Compare(b.from) })
	rows := []freeRow{}
	for day := startOfDay(sp.from.In(loc), 0, loc); day.Before(sp.to); day = startOfDay(day, 1, loc) {
		if !weekends && (day.Weekday() == time.Saturday || day.Weekday() == time.Sunday) {
			continue
		}
		// Clock times, so that a day with a clock change keeps its hours.
		at := time.Date(day.Year(), day.Month(), day.Day(), 0, int(open.Minutes()), 0, 0, loc)
		end := time.Date(day.Year(), day.Month(), day.Day(), 0, int(shut.Minutes()), 0, 0, loc)
		if at.Before(sp.from) {
			at = sp.from
		}
		if end.After(sp.to) {
			end = sp.to
		}
		add := func(to time.Time) {
			if to.Sub(at) >= least {
				rows = append(rows, freeRow{at.In(loc).Format("Mon"), local(at, loc), local(to, loc), int(to.Sub(at).Minutes())})
			}
		}
		for _, b := range bs {
			if !b.to.After(at) {
				continue
			}
			if !b.from.Before(end) {
				break
			}
			add(b.from)
			at = b.to
		}
		if at.Before(end) {
			add(end)
		}
	}
	return rows
}
