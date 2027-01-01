package apple

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"acorn/internal/domain"
	"acorn/internal/tools"
)

type wireReminder struct {
	ID       string     `json:"id"`
	Title    string     `json:"title"`
	List     string     `json:"list"`
	Notes    string     `json:"notes"`
	URL      string     `json:"url"`
	Due      *time.Time `json:"due"`
	DueDay   Day        `json:"dueDay"`
	Done     bool       `json:"done"`
	DoneAt   *time.Time `json:"doneAt"`
	Priority string     `json:"priority"`
	Repeats  string     `json:"repeats"`
	ReadOnly bool       `json:"readOnly"`
}

type reminderRow struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Due      string `json:"due,omitempty"`
	Day      string `json:"day,omitempty"`
	Overdue  bool   `json:"overdue,omitempty"`
	Done     bool   `json:"done,omitempty"`
	DoneAt   string `json:"doneAt,omitempty"`
	List     string `json:"list"`
	Priority string `json:"priority,omitempty"`
	Repeats  string `json:"repeats,omitempty"`
	URL      string `json:"url,omitempty"`
	Notes    string `json:"notes,omitempty"`
}

func (w wireReminder) due(loc *time.Location) string {
	if w.DueDay != "" {
		return string(w.DueDay)
	}
	return local(timeOr(w.Due), loc)
}

func (w wireReminder) dueText(loc *time.Location) string {
	switch {
	case w.DueDay != "":
		return w.DueDay.forPeople() + ", all day"
	case w.Due != nil:
		return fmt.Sprintf("%s (%s)", w.Due.In(loc).Format(timeText), loc)
	}
	return ""
}

func (w wireReminder) row(d Device, now time.Time, loc *time.Location, notes int) reminderRow {
	r := reminderRow{ID: tagID(d, w.ID), Title: w.Title, List: w.List, Due: w.due(loc), Done: w.Done, DoneAt: local(timeOr(w.DoneAt), loc),
		Priority: w.Priority, Repeats: w.Repeats, URL: w.URL, Notes: domain.Truncate(w.Notes, notes)}
	r.Day = weekday(r.Due)
	if !w.Done && r.Due != "" {
		if w.DueDay != "" {
			r.Overdue = w.DueDay < DayOf(now.In(loc))
		} else {
			r.Overdue = w.Due.Before(now)
		}
	}
	return r
}

type reminderArgs struct {
	ID       string  `json:"id"`
	Title    *string `json:"title"`
	Due      *string `json:"due"`
	List     string  `json:"list"`
	Notes    *string `json:"notes"`
	URL      *string `json:"url"`
	Priority string  `json:"priority"`
	Done     *bool   `json:"done"`
	Repeat   *Repeat `json:"repeat"`
	Device   string  `json:"device"`
}

func reminderProps() tools.Props {
	return tools.Props{"title": tools.Str("What to remember."), "due": tools.Str("2026-03-05T14:00 in the user's time zone (the device alerts then), or only a day."),
		"notes": tools.Str("Notes."), "url": tools.Str("Link."), "priority": tools.Enum("Priority.", priorities...), "repeat": repeatSchema()}
}

type reminderDraft struct {
	target
	Title    *string    `json:"title,omitempty"`
	Due      *time.Time `json:"due,omitempty"`
	TimeZone string     `json:"timeZone,omitempty"`
	DueDay   Day        `json:"dueDay,omitempty"`
	NoDue    bool       `json:"noDue,omitempty"`
	List     string     `json:"list,omitempty"`
	Notes    *string    `json:"notes,omitempty"`
	URL      *string    `json:"url,omitempty"`
	Priority string     `json:"priority,omitempty"`
	Done     *bool      `json:"done,omitempty"`
	Repeat   *Repeat    `json:"repeat,omitempty"`
}

func (a reminderArgs) draft(loc *time.Location) (reminderDraft, []string, error) {
	p := reminderDraft{Title: a.Title, List: a.List, Notes: a.Notes, URL: a.URL, Priority: a.Priority, Repeat: a.Repeat}
	var lines []string
	if a.Due != nil && *a.Due == "" {
		p.NoDue = true
		lines = append(lines, "Due: (removed)")
	} else if a.Due != nil {
		m, err := parseMoment("due", *a.Due, loc)
		if err != nil {
			return p, nil, err
		}
		if m.dayOnly {
			p.DueDay = DayOf(m.at)
			lines = append(lines, "Due: "+p.DueDay.forPeople())
		} else {
			at := m.at.UTC()
			p.Due, p.TimeZone = &at, loc.String()
			lines = append(lines, "Due: "+m.at.Format(timeText)+" ("+loc.String()+")")
		}
	}
	if a.Repeat != nil {
		text, err := a.Repeat.check()
		if err != nil {
			return p, nil, err
		}
		lines = append(lines, "Repeats: "+text)
	}
	if a.List != "" {
		lines = append(lines, "List: "+a.List)
	}
	if a.Priority != "" {
		if !slices.Contains(priorities, a.Priority) {
			return p, nil, errorf("priority must be none, low, medium or high.")
		}
		lines = append(lines, "Priority: "+a.Priority)
	}
	if a.URL != nil {
		lines = append(lines, "Link: "+*a.URL)
	}
	if a.Notes != nil {
		lines = append(lines, "Notes: "+*a.Notes)
	}
	return p, lines, nil
}

var priorities = []string{"none", "low", "medium", "high"}

func (s *Service) reminderTools() []tools.Tool {
	create := reminderProps()
	create["list"], create["device"] = tools.Str("Name of the list (default: the user's default list)."), tools.Str(deviceHelp)
	update := reminderProps()
	update["id"], update["list"], update["done"] = tools.Str("Reminder id."), tools.Str("Move it to this list."), tools.Flag("true ticks it off, false opens it again.")
	return tools.Merge([]tools.Tool{
		tool(s, "reminders_list", "Read reminders", "List the user's reminders, soonest due first, those without a date last. The answer also names all lists.", reads, tools.Kept,
			tools.Schema(tools.Props{"state": tools.Enum("Default open.", "open", "done", "all"), "list": tools.Str("Only this list (name)."), "dueFrom": tools.Str("Only due from this day or time on."),
				"dueTo": tools.Str("Only due up to this day (included) or time. For today and overdue: today's date."), "query": tools.Str("Only with this text."),
				"limit": tools.Int("Default 50, at most 200."), "cursor": tools.Str(cursorHelp), "device": tools.Str(deviceHelp)}), s.remindersList),
		tool(s, "reminder_create", "Add a reminder", "Add a reminder to the user's Reminders app.", changes, tools.Clean, tools.Schema(create, "title"), s.reminderCreate),
		tool(s, "reminder_update", "Change a reminder", "Change a reminder or tick it off. Fields you leave out stay; an empty due removes the date.", changes, tools.Kept, tools.Schema(update, "id"), s.reminderUpdate),
		tool(s, "reminder_delete", "Delete a reminder", "Delete a reminder. The user is always asked. To finish one, use reminder_save with its id and done: true instead.", deletes, tools.Kept, tools.Schema(tools.Props{"id": tools.Str("Reminder id.")}, "id"), s.reminderDelete),
	}, tools.Tool{Name: "reminder_save", Title: "Add or change a reminder",
		Description: "Add a reminder to the user's Reminders app, or change one. With id it changes that reminder or ticks it off: fields you leave out stay, and an empty due removes the date. Without id it adds a new one, which needs a title. To change or tick off a reminder that exists, find its id first with reminders_list.",
	}, tools.Props{"id": tools.Str("The reminder to change. Leave it out to add one."), "done": tools.Flag("With id: true ticks it off, false opens it again."),
		"list": tools.Str("Name of the list (for a new one the default is the user's default list; with id it moves there).")})
}

func (s *Service) remindersList(ctx context.Context, call tools.Call, a struct {
	State, List, DueFrom, DueTo, Query, Cursor, Device string
	Limit                                              int
}) (tools.Result, error) {
	loc := s.loc(ctx)
	if a.State == "" {
		a.State = "open"
	}
	p := tools.Props{"state": a.State, "list": a.List, "query": a.Query, "limit": limitOr(a.Limit, 50, 200), "timeZone": loc.String()}
	if a.DueFrom != "" {
		m, err := parseMoment("dueFrom", a.DueFrom, loc)
		if err != nil {
			return tools.Result{}, err
		}
		p["dueFrom"], p["dueFromDay"] = m.at.UTC().Format(time.RFC3339), DayOf(m.at)
	}
	if a.DueTo != "" {
		m, err := parseMoment("dueTo", a.DueTo, loc)
		if err != nil {
			return tools.Result{}, err
		}
		p["dueToDay"] = DayOf(m.at)
		if m.dayOnly {
			m.at = startOfDay(m.at, 1, loc)
		}
		p["dueTo"] = m.at.UTC().Format(time.RFC3339)
	}
	var out struct {
		page[wireReminder]
		Lists []string `json:"lists"`
	}
	d, err := s.askPage(ctx, p, a.Cursor, request{call: call, kind: Reminders, action: "reminders_list", device: a.Device}, &out)
	if err != nil {
		return tools.Result{}, err
	}
	rows := make([]reminderRow, len(out.Items))
	for i, w := range out.Items {
		rows[i] = w.row(d, s.Now(), loc, 300)
	}
	return tools.Text(tools.Table(tools.Props{"timeZone": loc.String(), "device": d.Name, "lists": out.Lists}, "reminders", rows, tagID(d, out.Next))), nil
}

func (s *Service) reminderCreate(ctx context.Context, call tools.Call, a reminderArgs) (tools.Result, error) {
	loc := s.loc(ctx)
	if a.Title == nil || strings.TrimSpace(*a.Title) == "" {
		return tools.Result{}, errorf("title is missing.")
	}
	p, lines, err := a.draft(loc)
	if err != nil {
		return tools.Result{}, err
	}
	if a.Repeat != nil && p.Due == nil && p.DueDay == "" {
		return tools.Result{}, errorf("A repeating reminder needs a due date.")
	}
	var w wireReminder
	d, err := s.create(ctx, request{call: call, kind: Reminders, action: "reminder_create", params: p, device: a.Device},
		card{title: "Add a reminder: " + domain.Truncate(*a.Title, 80), preview: strings.Join(append([]string{*a.Title}, lines...), "\n")}, &w)
	if err != nil {
		return tools.Result{}, err
	}
	return tools.Text("Added. " + tools.Compact(w.row(d, s.Now(), loc, 2000))), nil
}

func (s *Service) reminder(ctx context.Context, call tools.Call, id string) (wireReminder, error) {
	var w wireReminder
	_, err := s.askID(ctx, id, "id", tools.Props{}, request{call: call, kind: Reminders, action: "reminder"}, &w)
	if err == nil && w.ReadOnly {
		err = errorf("The list %q cannot be changed. Tell the user.", w.List)
	}
	return w, err
}

func (s *Service) reminderUpdate(ctx context.Context, call tools.Call, a reminderArgs) (tools.Result, error) {
	loc := s.loc(ctx)
	cur, err := s.reminder(ctx, call, a.ID)
	if err != nil {
		return tools.Result{}, err
	}
	p, lines, err := a.draft(loc)
	if err != nil {
		return tools.Result{}, err
	}
	p.Done = a.Done
	if p == (reminderDraft{}) {
		return tools.Result{}, errorf("Nothing to change: give at least one field besides id.")
	}
	title := "Change the reminder: "
	if a.Title != nil {
		if strings.TrimSpace(*a.Title) == "" {
			return tools.Result{}, errorf("The title cannot be empty.")
		}
		lines = append([]string{"New title: " + *a.Title}, lines...)
	}
	if a.Done != nil && *a.Done {
		lines = append(lines, "Tick it off")
		if p == (reminderDraft{Done: a.Done}) {
			title = "Tick off the reminder: "
		}
	} else if a.Done != nil {
		lines = append(lines, "Open it again")
	}
	now := "Now: " + cur.Title
	if v := cur.dueText(loc); v != "" {
		now += ", due " + v
	}
	var w wireReminder
	d, err := s.change(ctx, a.ID, &p, request{call: call, kind: Reminders, action: "reminder_update"},
		card{title: title + domain.Truncate(cur.Title, 80), preview: strings.Join(append([]string{now}, lines...), "\n")}, &w)
	if err != nil {
		return tools.Result{}, err
	}
	return tools.Text("Changed. " + tools.Compact(w.row(d, s.Now(), loc, 2000))), nil
}

func (s *Service) reminderDelete(ctx context.Context, call tools.Call, a struct{ ID string }) (tools.Result, error) {
	cur, err := s.reminder(ctx, call, a.ID)
	if err != nil {
		return tools.Result{}, err
	}
	lines := []string{cur.Title, "List: " + cur.List}
	if v := cur.dueText(s.loc(ctx)); v != "" {
		lines = append(lines, "Due: "+v)
	}
	if cur.Repeats != "" {
		lines = append(lines, "Repeats "+cur.Repeats+": all its dates are deleted")
	}
	if _, err := s.change(ctx, a.ID, &target{}, request{call: call, kind: Reminders, action: "reminder_delete"},
		card{title: "Delete the reminder: " + domain.Truncate(cur.Title, 80), preview: strings.Join(lines, "\n")}, nil); err != nil {
		return tools.Result{}, err
	}
	return tools.Text("Deleted the reminder " + tools.Compact(cur.Title) + "."), nil
}
