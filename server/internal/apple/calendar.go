package apple

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"acorn/internal/tools"
)

// wireEvent is an event as a device sends it. Times are UTC; an all-day
// event has days instead, because it has no time zone.
type wireEvent struct {
	ID           string         `json:"id"`
	Title        string         `json:"title"`
	Start        time.Time      `json:"start"`
	End          time.Time      `json:"end"`
	AllDay       bool           `json:"allDay"`
	FirstDay     string         `json:"firstDay"`
	LastDay      string         `json:"lastDay"`
	Calendar     string         `json:"calendar"`
	Location     string         `json:"location"`
	Notes        string         `json:"notes"`
	URL          string         `json:"url"`
	Organizer    string         `json:"organizer"`
	Attendees    []wireAttendee `json:"attendees"`
	MyAnswer     string         `json:"myAnswer"`
	Repeats      string         `json:"repeats"`
	Status       string         `json:"status"`
	Free         bool           `json:"free"`
	ReadOnly     bool           `json:"readOnly"`
	FromOthers   bool           `json:"fromOthers"`
	AlarmMinutes []int          `json:"alarmMinutes"`
}

type wireAttendee struct {
	Name   string `json:"name,omitempty"`
	Email  string `json:"email,omitempty"`
	Answer string `json:"answer,omitempty"`
}

// eventRow is an event as the model sees it.
type eventRow struct {
	ID        string         `json:"id"`
	Day       string         `json:"day"`
	Start     string         `json:"start"`
	End       string         `json:"end"`
	AllDay    bool           `json:"allDay,omitempty"`
	Title     string         `json:"title"`
	Calendar  string         `json:"calendar,omitempty"`
	Location  string         `json:"location,omitempty"`
	Repeats   string         `json:"repeats,omitempty"`
	MyAnswer  string         `json:"myAnswer,omitempty"`
	Status    string         `json:"status,omitempty"`
	Free      bool           `json:"showsAsFree,omitempty"`
	ReadOnly  bool           `json:"readOnly,omitempty"`
	Organizer string         `json:"organizer,omitempty"`
	Attendees []wireAttendee `json:"attendees,omitempty"`
	URL       string         `json:"url,omitempty"`
	Alarms    []int          `json:"alarmMinutesBefore,omitempty"`
	Notes     string         `json:"notes,omitempty"`
	HasNotes  bool           `json:"hasNotes,omitempty"`
}

func (e wireEvent) row(d Device, loc *time.Location, full bool) eventRow {
	r := eventRow{ID: tagID(d, e.ID), Title: e.Title, AllDay: e.AllDay, Calendar: e.Calendar, Location: clip(e.Location, 200), Repeats: e.Repeats,
		MyAnswer: e.MyAnswer, Status: e.Status, Free: e.Free, ReadOnly: e.ReadOnly}
	if e.AllDay {
		r.Start, r.End = e.FirstDay, e.LastDay
	} else {
		r.Start, r.End = local(e.Start, loc), local(e.End, loc)
	}
	r.Day = weekday(r.Start)
	if full {
		r.Location, r.Organizer, r.Attendees, r.URL, r.Alarms, r.Notes = e.Location, e.Organizer, e.Attendees, e.URL, e.AlarmMinutes, clip(e.Notes, 20000)
	} else {
		r.HasNotes = e.Notes != ""
	}
	return r
}

func (e wireEvent) when(loc *time.Location) string {
	return forPeople(e.Start, e.End, e.AllDay, e.FirstDay, e.LastDay, loc)
}

type eventPage struct {
	Items []wireEvent `json:"items"`
	Next  string      `json:"next"`
}

type repeatArg struct {
	Every    string   `json:"every"`
	Interval int      `json:"interval,omitempty"`
	Days     []string `json:"days,omitempty"`
	Until    string   `json:"until,omitempty"`
	Count    int      `json:"count,omitempty"`
}

func repeatSchema() props {
	return props{"type": "object", "additionalProperties": false, "required": []string{"every"}, "description": "Make it repeat.",
		"properties": props{"every": enum("Unit.", "day", "week", "month", "year"), "interval": num("Every n units (default 1)."),
			"days":  props{"type": "array", "items": props{"type": "string", "enum": weekdays}, "description": "Weekdays, for every: week."},
			"until": str("Last day, 2026-12-31."), "count": num("Or: number of times.")}}
}

var weekdays = []string{"mon", "tue", "wed", "thu", "fri", "sat", "sun"}

// check validates the rule and returns it for the device and for people.
func (r *repeatArg) check() (props, string, error) {
	if !slices.Contains([]string{"day", "week", "month", "year"}, r.Every) {
		return nil, "", errorf("repeat.every must be day, week, month or year.")
	}
	n := max(r.Interval, 1)
	p := props{"every": r.Every, "interval": n}
	text := "every " + r.Every
	if n > 1 {
		text = fmt.Sprintf("every %d %ss", n, r.Every)
	}
	if len(r.Days) > 0 {
		if r.Every != "week" {
			return nil, "", errorf("repeat.days works only with every: week.")
		}
		for _, d := range r.Days {
			if !slices.Contains(weekdays, d) {
				return nil, "", errorf("repeat.days: %q is not one of mon, tue, wed, thu, fri, sat, sun.", d)
			}
		}
		p["days"] = r.Days
		text += " on " + strings.Join(r.Days, ", ")
	}
	switch {
	case r.Until != "" && r.Count > 0:
		return nil, "", errorf("Give repeat.until or repeat.count, not both.")
	case r.Until != "":
		if _, err := time.Parse(dayLayout, r.Until); err != nil {
			return nil, "", errorf("repeat.until must be a day such as 2026-12-31.")
		}
		p["until"] = r.Until
		text += " until " + r.Until
	case r.Count > 0:
		p["count"] = r.Count
		text += fmt.Sprintf(", %d times", r.Count)
	}
	return p, text, nil
}

type eventArgs struct {
	ID           string     `json:"id"`
	Title        *string    `json:"title"`
	Start        string     `json:"start"`
	End          string     `json:"end"`
	Calendar     string     `json:"calendar"`
	Location     *string    `json:"location"`
	Notes        *string    `json:"notes"`
	URL          *string    `json:"url"`
	AlarmMinutes *[]int     `json:"alarmMinutesBefore"`
	Repeat       *repeatArg `json:"repeat"`
	Scope        string     `json:"scope"`
	Device       string     `json:"device"`
}

const eventCalendarHelp = "Name of the calendar (calendar_list shows them). Default: the user's default calendar."

func eventProps() props {
	return props{
		"title": str("Title."), "start": str("2026-03-05T14:00 in the user's time zone, or only a day (2026-03-05) for an all-day event."),
		"end":      str("End time, or for an all-day event the last day (it is part of the event). Default: one hour, or the same day."),
		"location": str("Place."), "notes": str("Notes."), "url": str("Link."),
		"alarmMinutesBefore": props{"type": "array", "items": props{"type": "integer"}, "description": "Alerts, in minutes before the start."},
	}
}

func scopeProp() props {
	return enum("For a repeating event: this (default) or future (this one and all after it).", "this", "future")
}

// times fills start and end for the device. startFrom is used when only the
// end is given.
func (a eventArgs) times(loc *time.Location, cur *wireEvent) (props, wireEvent, error) {
	var w wireEvent
	p := props{}
	if a.Start == "" && a.End == "" {
		return p, w, nil
	}
	if a.Start == "" {
		if cur == nil {
			return nil, w, errorf("start is missing.")
		}
		if cur.AllDay {
			a.Start = cur.FirstDay
		} else {
			a.Start = local(cur.Start, loc)
		}
	}
	st, err := parseMoment("start", a.Start, loc)
	if err != nil {
		return nil, w, err
	}
	w.AllDay = st.dayOnly
	if st.dayOnly {
		w.FirstDay, w.LastDay = a.Start, a.Start
		if cur != nil && cur.AllDay && a.End == "" {
			// Moved: keep the length.
			f, _ := time.Parse(dayLayout, cur.FirstDay)
			l, _ := time.Parse(dayLayout, cur.LastDay)
			n, _ := time.Parse(dayLayout, a.Start)
			w.LastDay = n.Add(l.Sub(f)).Format(dayLayout)
		}
		if a.End != "" {
			en, err := parseMoment("end", a.End, loc)
			if err != nil {
				return nil, w, err
			}
			if !en.dayOnly {
				return nil, w, errorf("start is a day and end is a time. Give both as days (all-day event) or both as times.")
			}
			w.LastDay = en.at.Format(dayLayout)
		}
		if w.LastDay < w.FirstDay {
			return nil, w, errorf("The event ends (%s) before it starts (%s).", w.LastDay, w.FirstDay)
		}
		p["allDay"], p["firstDay"], p["lastDay"] = true, w.FirstDay, w.LastDay
		return p, w, nil
	}
	w.Start, w.End = st.at, st.at.Add(time.Hour)
	if cur != nil && !cur.AllDay && a.End == "" {
		w.End = st.at.Add(cur.End.Sub(cur.Start))
	}
	if a.End != "" {
		en, err := parseMoment("end", a.End, loc)
		if err != nil {
			return nil, w, err
		}
		if en.dayOnly {
			return nil, w, errorf("start is a time and end is only a day. Give both as days (all-day event) or both as times.")
		}
		w.End = en.at
	}
	if !w.End.After(w.Start) {
		return nil, w, errorf("The event ends (%s) before it starts (%s).", local(w.End, loc), local(w.Start, loc))
	}
	p["allDay"], p["start"], p["end"], p["timeZone"] = false, w.Start.UTC().Format(time.RFC3339), w.End.UTC().Format(time.RFC3339), loc.String()
	return p, w, nil
}

// others adds the plain fields and describes them for the card.
func (a eventArgs) others(p props) []string {
	var lines []string
	text := func(key, label string, v *string) {
		if v == nil {
			return
		}
		p[key] = *v
		if *v == "" {
			lines = append(lines, label+": (removed)")
		} else {
			lines = append(lines, label+": "+*v)
		}
	}
	text("location", "Place", a.Location)
	text("url", "Link", a.URL)
	if a.AlarmMinutes != nil {
		p["alarmMinutes"] = *a.AlarmMinutes
		var ts []string
		for _, m := range *a.AlarmMinutes {
			ts = append(ts, fmt.Sprintf("%d min before", m))
		}
		lines = append(lines, "Alerts: "+orNone(ts))
	}
	text("notes", "Notes", a.Notes)
	return lines
}

func (s *Service) calendarTools() []tools.Tool {
	create := eventProps()
	create["calendar"], create["repeat"], create["device"] = str(eventCalendarHelp), repeatSchema(), str(deviceHelp)
	update := eventProps()
	update["id"], update["scope"], update["repeat"] = str("Event id."), scopeProp(), repeatSchema()
	return []tools.Tool{
		tool("calendar_list", "List calendars", "List the user's calendars.", reads, schema(props{"device": str(deviceHelp)}), s.calendarList),
		tool("calendar_events", "Read the calendar", "List events between two dates, soonest first, repeating events as single dates. An all-day event has days as start and end (the end day is part of it).",
			reads, schema(props{"from": str("First day or time (default: today)."), "to": str("Last day (included) or time (default: 7 days after from; at most 366 days)."),
				"query": str("Only events with this text in the title, place, notes or people."), "calendar": str("Only this calendar (name)."),
				"limit": num("Default 50, at most 200."), "cursor": str(cursorHelp), "device": str(deviceHelp)}), s.calendarEvents),
		tool("calendar_event_read", "Read an event", "Read one event with notes, people and alerts.", reads, schema(props{"id": str("Event id.")}, "id"), s.calendarRead),
		tool("calendar_free", "Find free time", "Find times when the user has no event, between two dates.",
			reads, schema(props{"from": str("First day or time (default: now)."), "to": str("Last day (default: 7 days after from; at most 62 days)."), "minutes": num("Shortest useful length (default 30)."),
				"dayStart": str("Earliest time of day, default 09:00."), "dayEnd": str("Latest time of day, default 18:00."), "weekends": flag("Also Saturday and Sunday."), "device": str(deviceHelp)}), s.calendarFree),
		tool("calendar_event_create", "Add an event", "Add an event to the user's calendar. It cannot invite people.", changes, schema(create, "title", "start"), s.calendarCreate),
		tool("calendar_event_update", "Change an event", "Change an event. Fields you leave out stay as they are; an empty text removes a field. When only start changes, the length stays.", changes, schema(update, "id"), s.calendarUpdate),
		tool("calendar_event_delete", "Delete an event", "Delete an event. The user is always asked.", deletes, schema(props{"id": str("Event id."), "scope": scopeProp()}, "id"), s.calendarDelete),
	}
}

func (s *Service) calendarList(ctx context.Context, call tools.Call, a struct{ Device string }) (tools.Result, error) {
	if err := s.mayRead(ctx, call, "calendar_list", "List calendars"); err != nil {
		return tools.Result{}, err
	}
	var out struct {
		Items []struct {
			Name     string `json:"name"`
			Account  string `json:"account,omitempty"`
			ReadOnly bool   `json:"readOnly,omitempty"`
			Default  bool   `json:"default,omitempty"`
		} `json:"items"`
	}
	d, err := s.ask(ctx, request{call: call, kind: Calendar, action: "calendar_list", device: a.Device}, &out)
	if err != nil {
		return tools.Result{}, err
	}
	return tools.Text(table(props{"device": d.Name}, "calendars", anys(out.Items), "")), nil
}

func anys[T any](in []T) []any {
	out := make([]any, len(in))
	for i, v := range in {
		out[i] = v
	}
	return out
}

func (s *Service) calendarEvents(ctx context.Context, call tools.Call, a struct {
	From, To, Query, Calendar, Cursor, Device string
	Limit                                     int
}) (tools.Result, error) {
	if err := s.mayRead(ctx, call, "calendar_events", "Read the calendar"); err != nil {
		return tools.Result{}, err
	}
	loc := s.loc(ctx)
	sp, err := parseSpan(a.From, a.To, s.Now(), loc, 7, 366, true)
	if err != nil {
		return tools.Result{}, err
	}
	p := sp.params(loc)
	p["query"], p["calendar"], p["limit"] = a.Query, a.Calendar, limitOr(a.Limit, 50, 200)
	var out eventPage
	d, err := s.askPage(ctx, request{call: call, kind: Calendar, action: "calendar_events", params: p, device: a.Device}, a.Cursor, &out)
	if err != nil {
		return tools.Result{}, err
	}
	rows, others := make([]any, len(out.Items)), false
	for i, e := range out.Items {
		rows[i] = e.row(d, loc, false)
		others = others || e.FromOthers
	}
	text := table(props{"timeZone": loc.String(), "from": local(sp.from, loc), "to": local(sp.to, loc), "device": d.Name}, "events", rows, nextCursor(d, out.Next))
	if others {
		return s.fromOthers(ctx, call, Calendar, d, text), nil
	}
	return tools.Text(text), nil
}

func (s *Service) event(ctx context.Context, call tools.Call, id string) (Device, wireEvent, error) {
	var e wireEvent
	d, err := s.askID(ctx, id, "id", request{call: call, kind: Calendar, action: "calendar_event"}, &e)
	return d, e, err
}

func (s *Service) calendarRead(ctx context.Context, call tools.Call, a struct{ ID string }) (tools.Result, error) {
	if err := s.mayRead(ctx, call, "calendar_event_read", "Read an event"); err != nil {
		return tools.Result{}, err
	}
	d, e, err := s.event(ctx, call, a.ID)
	if err != nil {
		return tools.Result{}, err
	}
	loc := s.loc(ctx)
	text := compact(struct {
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
	p, w, err := a.times(loc, nil)
	if err != nil {
		return tools.Result{}, err
	}
	if w.Start.IsZero() && w.FirstDay == "" {
		return tools.Result{}, errorf("start is missing.")
	}
	p["title"] = *a.Title
	lines := []string{w.when(loc)}
	if a.Repeat != nil {
		rp, text, err := a.Repeat.check()
		if err != nil {
			return tools.Result{}, err
		}
		p["repeat"] = rp
		lines = append(lines, "Repeats: "+text)
	}
	if a.Calendar != "" {
		p["calendar"] = a.Calendar
		lines = append(lines, "Calendar: "+a.Calendar)
	}
	lines = append(lines, a.others(p)...)
	// Find the device before the user is asked: a card for something that
	// cannot be done wastes their time.
	r := request{call: call, kind: Calendar, action: "calendar_event_create", params: p, device: a.Device, write: true}
	if r.device, err = s.reachable(ctx, r); err != nil {
		return tools.Result{}, err
	}
	if err := s.allow(ctx, call, card{tool: "calendar_event_create", title: "Add to the calendar: " + clip(*a.Title, 80), preview: strings.Join(lines, "\n"), effect: changes}); err != nil {
		return tools.Result{}, err
	}
	var e wireEvent
	d, err := s.ask(ctx, r, &e)
	if err != nil {
		return tools.Result{}, err
	}
	return tools.Text("Added. " + compact(e.row(d, loc, true))), nil
}

// reachable checks that a device can take a request and returns its id.
func (s *Service) reachable(ctx context.Context, r request) (string, error) {
	ov, err := s.Overview(ctx)
	if err != nil {
		return "", err
	}
	if r.device == "" {
		if l := candidates(ov.Devices, r.kind); len(l) > 0 {
			return l[0].ID, nil
		}
		return "", unavailable(ov.Devices, r.kind, s.Now())
	}
	for _, d := range ov.Devices {
		if d.ID == r.device || strings.EqualFold(d.Name, r.device) {
			if !d.Kinds[r.kind].usable() || !d.Online || !d.Awake {
				return "", whyNot(d, r.kind, s.Now())
			}
			return d.ID, nil
		}
	}
	return "", errorf("There is no device named %q.", r.device)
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

func readOnlyEvent(e wireEvent) error {
	return errorf("This event is in the calendar %q, which cannot be changed (a subscription, or an invitation that belongs to somebody else). Tell the user.", e.Calendar)
}

func (s *Service) calendarUpdate(ctx context.Context, call tools.Call, a eventArgs) (tools.Result, error) {
	loc := s.loc(ctx)
	scope, err := checkScope(a.Scope)
	if err != nil {
		return tools.Result{}, err
	}
	d, cur, err := s.event(ctx, call, a.ID)
	if err != nil {
		return tools.Result{}, err
	}
	if cur.ReadOnly {
		return tools.Result{}, readOnlyEvent(cur)
	}
	p, w, err := a.times(loc, &cur)
	if err != nil {
		return tools.Result{}, err
	}
	lines := []string{"Now: " + cur.Title + ", " + cur.when(loc)}
	if a.Title != nil {
		if strings.TrimSpace(*a.Title) == "" {
			return tools.Result{}, errorf("The title cannot be empty.")
		}
		p["title"] = *a.Title
		lines = append(lines, "New title: "+*a.Title)
	}
	if a.Start != "" || a.End != "" {
		lines = append(lines, "New time: "+w.when(loc))
	}
	if a.Repeat != nil {
		rp, text, err := a.Repeat.check()
		if err != nil {
			return tools.Result{}, err
		}
		p["repeat"] = rp
		scope = "future"
		lines = append(lines, "Repeats: "+text)
	}
	lines = append(lines, a.others(p)...)
	if len(p) == 0 {
		return tools.Result{}, errorf("Nothing to change: give at least one field besides id.")
	}
	p["scope"] = scope
	if cur.Repeats != "" {
		lines = append(lines, "Applies to: "+scopeText(scope))
	}
	if err := s.allow(ctx, call, card{tool: "calendar_event_update", title: "Change the event: " + clip(cur.Title, 80), preview: strings.Join(lines, "\n"), effect: changes}); err != nil {
		return tools.Result{}, err
	}
	var e wireEvent
	d, err = s.askID(ctx, a.ID, "id", request{call: call, kind: Calendar, action: "calendar_event_update", params: p, write: true}, &e)
	if err != nil {
		return tools.Result{}, err
	}
	return tools.Text("Changed. " + compact(e.row(d, loc, true))), nil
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
	_, cur, err := s.event(ctx, call, a.ID)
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
		lines = append(lines, fmt.Sprintf("%d people are invited; the calendar can tell them.", len(cur.Attendees)))
	}
	if err := s.allow(ctx, call, card{tool: "calendar_event_delete", title: "Delete the event: " + clip(cur.Title, 80), preview: strings.Join(lines, "\n"), effect: deletes}); err != nil {
		return tools.Result{}, err
	}
	if _, err = s.askID(ctx, a.ID, "id", request{call: call, kind: Calendar, action: "calendar_event_delete", params: props{"scope": scope}, write: true}, nil); err != nil {
		return tools.Result{}, err
	}
	return tools.Text("Deleted: " + compact(cur.Title) + ", " + cur.when(loc) + "."), nil
}

// --- free time ---

func (s *Service) calendarFree(ctx context.Context, call tools.Call, a struct {
	From, To, DayStart, DayEnd, Device string
	Minutes                            int
	Weekends                           bool
}) (tools.Result, error) {
	if err := s.mayRead(ctx, call, "calendar_free", "Find free time"); err != nil {
		return tools.Result{}, err
	}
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
	p := sp.params(loc)
	p["limit"] = 200
	var all []wireEvent
	r := request{call: call, kind: Calendar, action: "calendar_events", params: p, device: a.Device}
	d, cursor := Device{}, ""
	for page := 0; ; page++ {
		var out eventPage
		if d, err = s.askPage(ctx, r, cursor, &out); err != nil {
			return tools.Result{}, err
		}
		all = append(all, out.Items...)
		if out.Next == "" {
			break
		}
		if page == 50 {
			return tools.Result{}, errorf("There are too many events in this range. Ask for fewer days.")
		}
		cursor = nextCursor(d, out.Next)
	}
	rows := freeTime(all, sp, loc, open, shut, time.Duration(limitOr(a.Minutes, 30, 24*60))*time.Minute, a.Weekends)
	return tools.Text(table(props{"timeZone": loc.String(), "device": d.Name, "events": len(all)}, "free", anys(rows), "")), nil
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
func freeTime(events []wireEvent, sp span, loc *time.Location, open, shut, least time.Duration, weekends bool) []freeRow {
	type busy struct{ from, to time.Time }
	var bs []busy
	for _, e := range events {
		if e.Free || e.MyAnswer == "declined" || e.Status == "cancelled" {
			continue
		}
		if e.AllDay {
			f, err1 := time.ParseInLocation(dayLayout, e.FirstDay, loc)
			l, err2 := time.ParseInLocation(dayLayout, e.LastDay, loc)
			if err1 == nil && err2 == nil {
				bs = append(bs, busy{f, l.AddDate(0, 0, 1)})
			}
			continue
		}
		bs = append(bs, busy{e.Start, e.End})
	}
	slices.SortFunc(bs, func(a, b busy) int { return a.from.Compare(b.from) })
	rows := []freeRow{}
	first := sp.from.In(loc)
	for day := time.Date(first.Year(), first.Month(), first.Day(), 0, 0, 0, 0, loc); day.Before(sp.to); day = day.AddDate(0, 0, 1) {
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
