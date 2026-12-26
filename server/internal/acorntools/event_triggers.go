package acorntools

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"acorn/internal/appevents"
	"acorn/internal/approvals"
	"acorn/internal/appsources"
	"acorn/internal/domain"
	"acorn/internal/routines"
	"acorn/internal/tools"
)

// eventArg is an event trigger as a bot writes it.
type eventArg struct {
	Source  string   `json:"source"`
	Account string   `json:"account"`
	Events  []string `json:"events"`
	Filters []struct {
		Field  string   `json:"field"`
		Op     string   `json:"op"`
		Values []string `json:"values"`
	} `json:"filters"`
	Repos       []string `json:"repos"`
	Folder      string   `json:"folder"`
	LeadMinutes int      `json:"leadMinutes"`
}

var eventSchema = map[string]any{"type": "object", "description": "What happens in an app. event_sources lists the apps, events, fields and accounts.",
	"properties": map[string]any{
		"source":  tools.Enum("The app.", appevents.Email, appevents.GitHub, appevents.Linear, appevents.Calendar),
		"account": tools.Str("Name or id of the connected account (may be left out when there is only one; public GitHub repositories need none)."),
		"events":  tools.List("Names of the events, e.g. message.received."),
		"filters": map[string]any{"type": "array", "description": "All must hold. Of the values of one filter any is enough.", "items": map[string]any{"type": "object",
			"properties": map[string]any{"field": tools.Str("A field of the app."), "op": tools.Enum("is (default), contains or not", "is", "contains", "not"),
				"values": map[string]any{"type": "array", "items": map[string]any{"type": "string"}}}, "required": []string{"field", "values"}}},
		"repos":       tools.List("For github: owner/name, up to 5."),
		"folder":      tools.Str("For email: the folder (default: the inbox)."),
		"leadMinutes": tools.Num("For calendar event.starts_soon: minutes before the start (min 5, default 15)."),
	}, "required": []string{"source", "events"}}

type eventSourceView struct {
	Source   string             `json:"source"`
	Events   map[string]string  `json:"events"` // name → what it means
	Fields   map[string]string  `json:"fields"` // name → what it means
	Accounts []eventAccountView `json:"accounts"`
	Note     string             `json:"note,omitempty"`
}

type eventAccountView struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// eventSourcesTool lists what can start a routine.
func (p *Provider) eventSourcesTool() tools.Tool {
	return tools.Tool{
		Name: "event_sources", Class: reads, Answer: tools.Clean,
		Description: "List the apps whose events can start a routine (email, GitHub, Linear, calendar), with their events, filter fields and the accounts the user connected.",
		InputSchema: tools.Schema(tools.Props{}),
		Handler: handler(func(ctx context.Context, call tools.Call, _ struct{}) (tools.Result, error) {
			accounts, err := p.Store.EventAccounts(ctx)
			if err != nil {
				return tools.Result{}, err
			}
			var out []eventSourceView
			for _, d := range appevents.Catalog() {
				v := eventSourceView{Source: d.ID, Events: map[string]string{}, Fields: map[string]string{}, Accounts: []eventAccountView{}}
				for _, e := range d.Events {
					v.Events[e.Name] = e.Label
				}
				for _, f := range d.Fields {
					v.Fields[f.Name] = f.Label + ", e.g. " + f.Example
				}
				for _, a := range accounts {
					if a.Source == d.ID {
						v.Accounts = append(v.Accounts, eventAccountView{ID: a.ID, Name: a.Name})
					}
				}
				switch {
				case d.ID == appevents.Calendar && !p.mayCalendar(ctx, call.BotID):
					v.Note = noCalendar
				case d.Account == "required" && len(v.Accounts) == 0:
					v.Note = connectHelp(d.Label)
				case d.Account == "optional" && len(v.Accounts) == 0:
					v.Note = "Public repositories work without an account. For private ones: " + connectHelp(d.Label)
				}
				out = append(out, v)
			}
			return jsonResult(out), nil
		}),
	}
}

const noCalendar = "You may not use the calendar. The user can allow it in your settings, under Access."

func connectHelp(app string) string {
	return "the user must connect " + app + " first: in Acorn, Routines, New Routine, Add trigger, " + app + ". You cannot do it for them, and never ask for a password in the chat."
}

func (p *Provider) mayCalendar(ctx context.Context, botID string) bool {
	return p.Apps.Calendars.MayReadCalendar(ctx, botID)
}

func (p *Provider) resolveEvent(ctx context.Context, bot domain.Bot, a *eventArg) (domain.EventConfig, error) {
	var c domain.EventConfig
	if a == nil {
		return c, errors.New("an event trigger needs \"event\"")
	}
	c = domain.EventConfig{Source: a.Source, Events: a.Events, Repos: a.Repos, Folder: a.Folder, LeadMinutes: a.LeadMinutes}
	for _, f := range a.Filters {
		c.Filters = append(c.Filters, domain.Filter{Field: f.Field, Op: f.Op, Values: f.Values})
	}
	accounts, err := p.Store.EventAccounts(ctx)
	if err != nil {
		return c, err
	}
	accounts = slices.DeleteFunc(accounts, func(x domain.EventAccount) bool { return x.Source != a.Source })
	ref := strings.TrimSpace(a.Account)
	var names []string
	for _, x := range accounts {
		names = append(names, x.Name)
		if ref != "" && (x.ID == ref || strings.EqualFold(x.Name, ref)) {
			c.AccountID = x.ID
		}
	}
	i := slices.IndexFunc(appevents.Catalog(), func(d appevents.SourceDef) bool { return d.ID == a.Source })
	switch {
	case i < 0 || c.AccountID != "": // Normalize finds the first mistake
	case ref != "":
		return c, fmt.Errorf("there is no account %q; there is: %s", ref, strings.Join(names, ", "))
	case a.Source == appevents.Calendar:
		if !p.mayCalendar(ctx, bot.ID) {
			return c, errors.New(noCalendar)
		}
	case len(accounts) == 1:
		c.AccountID = accounts[0].ID
	case len(accounts) > 1:
		return c, fmt.Errorf("name the account: %s", strings.Join(names, ", "))
	case appevents.Catalog()[i].Account == "required":
		return c, errors.New(connectHelp(appevents.Catalog()[i].Label))
	}
	return c, p.Apps.Normalize(ctx, &c)
}

// askForTriggers asks the user before a routine gets a trigger that runs a
// new command or reads with one of the user's sign-ins.
func (p *Provider) askForTriggers(ctx context.Context, call tools.Call, routineName string, old, ts []domain.Trigger) error {
	for _, t := range ts {
		if t.Event == nil || t.Event.AccountID == "" {
			continue
		}
		if slices.ContainsFunc(old, func(o domain.Trigger) bool {
			return o.Event != nil && appsources.SameSource(o.Event, t.Event) && appsources.SameFilters(o.Event, t.Event)
		}) {
			continue
		}
		name := p.Apps.AccountName(ctx, t.Event.AccountID)
		what := routines.EventText(*t.Event, name)
		d := p.Approvals.Ask(ctx, approvals.Request{BotID: call.BotID, TurnID: p.Engine.TurnOf(ctx, call), Kind: "fetch", Server: "acorn", Tool: "routine_event",
			Title:   fmt.Sprintf("Start “%s” for events of %s", routineName, name),
			Input:   domain.MustJSON(map[string]any{"routine": routineName, "account": name, "when": what}),
			Preview: "Starts when\n" + what + "\n\nThe bot then reads these events (for mail: the sender, subject and text) without asking again.",
			Options: allowOrDeny})
		if !d.Allowed {
			return errors.New(denied(d, "The user did not allow a trigger with "+name+".", "Nobody answered the approval request in time, so the trigger was not made."))
		}
	}
	return p.askForCommands(ctx, call, routineName, old, ts)
}
