package apple

import (
	"context"
	"fmt"
	"strings"
	"time"

	"acorn/internal/tools"
)

type wireReminder struct {
	ID       string     `json:"id"`
	Title    string     `json:"title"`
	List     string     `json:"list"`
	Notes    string     `json:"notes"`
	URL      string     `json:"url"`
	Due      *time.Time `json:"due"`
	DueDay   string     `json:"dueDay"`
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
		return w.DueDay
	}
	return local(timeOr(w.Due), loc)
}

// dueText is the due date on a card.
func (w wireReminder) dueText(loc *time.Location) string {
	switch {
	case w.DueDay != "":
		return forPeople(time.Time{}, time.Time{}, true, w.DueDay, w.DueDay, loc)
	case w.Due != nil:
		return fmt.Sprintf("%s (%s)", w.Due.In(loc).Format("Mon 2 Jan 2006, 15:04"), loc)
	}
	return ""
}

func (w wireReminder) row(d Device, now time.Time, loc *time.Location, notes int) reminderRow {
	r := reminderRow{ID: tagID(d, w.ID), Title: w.Title, List: w.List, Due: w.due(loc), Done: w.Done, DoneAt: local(timeOr(w.DoneAt), loc),
		Priority: w.Priority, Repeats: w.Repeats, URL: w.URL, Notes: clip(w.Notes, notes)}
	r.Day = weekday(r.Due)
	if !w.Done && r.Due != "" {
		if w.DueDay != "" {
			r.Overdue = w.DueDay < now.In(loc).Format(dayLayout)
		} else {
			r.Overdue = w.Due.Before(now)
		}
	}
	return r
}

type reminderArgs struct {
	ID       string     `json:"id"`
	Title    *string    `json:"title"`
	Due      *string    `json:"due"`
	List     string     `json:"list"`
	Notes    *string    `json:"notes"`
	URL      *string    `json:"url"`
	Priority string     `json:"priority"`
	Done     *bool      `json:"done"`
	Repeat   *repeatArg `json:"repeat"`
	Device   string     `json:"device"`
}

func reminderProps() props {
	return props{"title": str("What to remember."), "due": str("2026-03-05T14:00 in the user's time zone (the device alerts then), or only a day."),
		"notes": str("Notes."), "url": str("Link."), "priority": enum("Priority.", "none", "low", "medium", "high"), "repeat": repeatSchema()}
}

// fields fills the parameters and describes them for the card.
func (a reminderArgs) fields(loc *time.Location) (props, []string, error) {
	p, lines := props{}, []string{}
	if a.Due != nil {
		if *a.Due == "" {
			p["noDue"] = true
			lines = append(lines, "Due: (removed)")
		} else {
			m, err := parseMoment("due", *a.Due, loc)
			if err != nil {
				return nil, nil, err
			}
			if m.dayOnly {
				p["dueDay"] = m.at.Format(dayLayout)
				lines = append(lines, "Due: "+m.at.Format("Mon 2 Jan 2006"))
			} else {
				p["due"], p["timeZone"] = m.at.UTC().Format(time.RFC3339), loc.String()
				lines = append(lines, "Due: "+m.at.Format("Mon 2 Jan 2006, 15:04")+" ("+loc.String()+")")
			}
		}
	}
	if a.Repeat != nil {
		rp, text, err := a.Repeat.check()
		if err != nil {
			return nil, nil, err
		}
		p["repeat"] = rp
		lines = append(lines, "Repeats: "+text)
	}
	if a.List != "" {
		p["list"] = a.List
		lines = append(lines, "List: "+a.List)
	}
	if a.Priority != "" {
		switch a.Priority {
		case "none", "low", "medium", "high":
		default:
			return nil, nil, errorf("priority must be none, low, medium or high.")
		}
		p["priority"] = a.Priority
		lines = append(lines, "Priority: "+a.Priority)
	}
	if a.URL != nil {
		p["url"] = *a.URL
		lines = append(lines, "Link: "+*a.URL)
	}
	if a.Notes != nil {
		p["notes"] = *a.Notes
		lines = append(lines, "Notes: "+*a.Notes)
	}
	return p, lines, nil
}

func (s *Service) reminderTools() []tools.Tool {
	create := reminderProps()
	create["list"], create["device"] = str("Name of the list (default: the user's default list)."), str(deviceHelp)
	update := reminderProps()
	update["id"], update["list"], update["done"] = str("Reminder id."), str("Move it to this list."), flag("true ticks it off, false opens it again.")
	return []tools.Tool{
		tool("reminders_list", "Read reminders", "List the user's reminders, soonest due first, those without a date last. The answer also names all lists.", reads,
			schema(props{"state": enum("Default open.", "open", "done", "all"), "list": str("Only this list (name)."), "dueFrom": str("Only due from this day or time on."),
				"dueTo": str("Only due up to this day (included) or time. For today and overdue: today's date."), "query": str("Only with this text."),
				"limit": num("Default 50, at most 200."), "cursor": str(cursorHelp), "device": str(deviceHelp)}), s.remindersList),
		tool("reminder_create", "Add a reminder", "Add a reminder to the user's Reminders app.", changes, schema(create, "title"), s.reminderCreate),
		tool("reminder_update", "Change a reminder", "Change a reminder or tick it off. Fields you leave out stay; an empty due removes the date.", changes, schema(update, "id"), s.reminderUpdate),
		tool("reminder_delete", "Delete a reminder", "Delete a reminder. The user is always asked. To finish one, use reminder_update with done: true instead.", deletes, schema(props{"id": str("Reminder id.")}, "id"), s.reminderDelete),
	}
}

func (s *Service) remindersList(ctx context.Context, call tools.Call, a struct {
	State, List, DueFrom, DueTo, Query, Cursor, Device string
	Limit                                              int
}) (tools.Result, error) {
	if err := s.mayRead(ctx, call, "reminders_list", "Read reminders"); err != nil {
		return tools.Result{}, err
	}
	loc := s.loc(ctx)
	if a.State == "" {
		a.State = "open"
	}
	p := props{"state": a.State, "list": a.List, "query": a.Query, "limit": limitOr(a.Limit, 50, 200), "timeZone": loc.String()}
	if a.DueFrom != "" {
		m, err := parseMoment("dueFrom", a.DueFrom, loc)
		if err != nil {
			return tools.Result{}, err
		}
		p["dueFrom"], p["dueFromDay"] = m.at.UTC().Format(time.RFC3339), m.at.Format(dayLayout)
	}
	if a.DueTo != "" {
		m, err := parseMoment("dueTo", a.DueTo, loc)
		if err != nil {
			return tools.Result{}, err
		}
		p["dueToDay"] = m.at.Format(dayLayout)
		if m.dayOnly {
			m.at = m.at.AddDate(0, 0, 1)
		}
		p["dueTo"] = m.at.UTC().Format(time.RFC3339)
	}
	var out struct {
		Items []wireReminder `json:"items"`
		Lists []string       `json:"lists"`
		Next  string         `json:"next"`
	}
	d, err := s.askPage(ctx, request{call: call, kind: Reminders, action: "reminders_list", params: p, device: a.Device}, a.Cursor, &out)
	if err != nil {
		return tools.Result{}, err
	}
	rows := make([]any, len(out.Items))
	for i, w := range out.Items {
		rows[i] = w.row(d, s.Now(), loc, 300)
	}
	return tools.Text(table(props{"timeZone": loc.String(), "device": d.Name, "lists": out.Lists}, "reminders", rows, nextCursor(d, out.Next))), nil
}

func (s *Service) reminderCreate(ctx context.Context, call tools.Call, a reminderArgs) (tools.Result, error) {
	loc := s.loc(ctx)
	if a.Title == nil || strings.TrimSpace(*a.Title) == "" {
		return tools.Result{}, errorf("title is missing.")
	}
	p, lines, err := a.fields(loc)
	if err != nil {
		return tools.Result{}, err
	}
	if a.Repeat != nil && p["due"] == nil && p["dueDay"] == nil {
		return tools.Result{}, errorf("A repeating reminder needs a due date.")
	}
	p["title"] = *a.Title
	r := request{call: call, kind: Reminders, action: "reminder_create", params: p, device: a.Device, write: true}
	if r.device, err = s.reachable(ctx, r); err != nil {
		return tools.Result{}, err
	}
	if err := s.allow(ctx, call, card{tool: "reminder_create", title: "Add a reminder: " + clip(*a.Title, 80), preview: strings.Join(append([]string{*a.Title}, lines...), "\n"), effect: changes}); err != nil {
		return tools.Result{}, err
	}
	var w wireReminder
	d, err := s.ask(ctx, r, &w)
	if err != nil {
		return tools.Result{}, err
	}
	return tools.Text("Added. " + compact(w.row(d, s.Now(), loc, 2000))), nil
}

func (s *Service) reminder(ctx context.Context, call tools.Call, id string) (wireReminder, error) {
	var w wireReminder
	_, err := s.askID(ctx, id, "id", request{call: call, kind: Reminders, action: "reminder"}, &w)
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
	p, lines, err := a.fields(loc)
	if err != nil {
		return tools.Result{}, err
	}
	title := "Change the reminder: "
	if a.Title != nil {
		if strings.TrimSpace(*a.Title) == "" {
			return tools.Result{}, errorf("The title cannot be empty.")
		}
		p["title"] = *a.Title
		lines = append([]string{"New title: " + *a.Title}, lines...)
	}
	if a.Done != nil {
		p["done"] = *a.Done
		if *a.Done {
			lines = append(lines, "Tick it off")
			if len(p) == 1 {
				title = "Tick off the reminder: "
			}
		} else {
			lines = append(lines, "Open it again")
		}
	}
	if len(p) == 0 {
		return tools.Result{}, errorf("Nothing to change: give at least one field besides id.")
	}
	now := "Now: " + cur.Title
	if v := cur.dueText(loc); v != "" {
		now += ", due " + v
	}
	if err := s.allow(ctx, call, card{tool: "reminder_update", title: title + clip(cur.Title, 80), preview: strings.Join(append([]string{now}, lines...), "\n"), effect: changes}); err != nil {
		return tools.Result{}, err
	}
	var w wireReminder
	d, err := s.askID(ctx, a.ID, "id", request{call: call, kind: Reminders, action: "reminder_update", params: p, write: true}, &w)
	if err != nil {
		return tools.Result{}, err
	}
	return tools.Text("Changed. " + compact(w.row(d, s.Now(), loc, 2000))), nil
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
	if err := s.allow(ctx, call, card{tool: "reminder_delete", title: "Delete the reminder: " + clip(cur.Title, 80), preview: strings.Join(lines, "\n"), effect: deletes}); err != nil {
		return tools.Result{}, err
	}
	if _, err := s.askID(ctx, a.ID, "id", request{call: call, kind: Reminders, action: "reminder_delete", write: true}, nil); err != nil {
		return tools.Result{}, err
	}
	return tools.Text("Deleted the reminder " + compact(cur.Title) + "."), nil
}
