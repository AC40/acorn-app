package acorntools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"acorn/internal/approvals"
	"acorn/internal/domain"
	"acorn/internal/routines"
	"acorn/internal/tools"
	"acorn/internal/usertz"
)

type routineCreateArgs struct {
	Name     string       `json:"name"`
	Prompt   string       `json:"prompt"`
	Schedule *scheduleArg `json:"schedule"`
	Triggers []triggerArg `json:"triggers"`
	Notify   string       `json:"notify"`
	Bot      string       `json:"bot"`
	optionArgs
}

// routineView is a routine as a bot reads it.
type routineView struct {
	ID         string                 `json:"id"`
	Name       string                 `json:"name"`
	Prompt     string                 `json:"prompt"`
	Triggers   []triggerView          `json:"triggers"`
	WhenText   string                 `json:"whenText"`
	Enabled    bool                   `json:"enabled"`
	Notify     string                 `json:"notify"`
	NextRunAt  *time.Time             `json:"nextRunAt"`
	LastRunAt  *time.Time             `json:"lastRunAt"`
	LastStatus *domain.RunStatus      `json:"lastStatus"`
	Running    bool                   `json:"running"`
	BotID      string                 `json:"botId"`
	Options    domain.RoutineOptions  `json:"options"`
	Progress   domain.RoutineProgress `json:"progress"`
}

// triggerView has the fields that belong to the type of the trigger.
type triggerView struct {
	ID           string              `json:"id"`
	Type         domain.TriggerType  `json:"type"`
	Text         string              `json:"text"`
	Paused       bool                `json:"paused"`
	PausedReason *string             `json:"pausedReason,omitempty"`
	Schedule     *domain.Schedule    `json:"schedule,omitempty"`
	NextRunAt    *time.Time          `json:"nextRunAt,omitempty"`
	URL          string              `json:"url,omitempty"`
	Event        *domain.EventConfig `json:"event,omitempty"`
	LastEventAt  *time.Time          `json:"lastEventAt,omitempty"`
	Watch        *domain.WatchConfig `json:"watch,omitempty"`
	LastChangeAt *time.Time          `json:"lastChangeAt,omitempty"`
	LastCheckAt  *time.Time          `json:"lastCheckAt,omitempty"`
	LastError    *string             `json:"lastError,omitempty"`
}

func viewRoutine(r domain.Routine) routineView {
	v := routineView{ID: r.ID, Name: r.Name, Prompt: r.Prompt, Triggers: make([]triggerView, 0, len(r.Triggers)), WhenText: r.HumanSchedule,
		Enabled: r.Enabled, Notify: r.Notify, NextRunAt: r.NextRunAt, LastRunAt: r.LastRunAt, LastStatus: r.LastStatus, Running: r.Running,
		BotID: r.BotID, Options: r.RoutineOptions, Progress: r.RoutineProgress}
	for _, t := range r.Triggers {
		tv := triggerView{ID: t.ID, Type: t.Type, Text: t.HumanText, Paused: t.Paused, PausedReason: t.State.PausedReason}
		switch t.Type {
		case domain.TriggerSchedule:
			tv.Schedule, tv.NextRunAt = t.Schedule, t.State.NextRunAt
		case domain.TriggerWebhook:
			if t.Webhook != nil {
				tv.URL = t.Webhook.URL
			}
		case domain.TriggerEvent:
			tv.Event, tv.LastEventAt = t.Event, t.State.LastChangeAt
			tv.LastCheckAt, tv.LastError = t.State.LastCheckAt, t.State.LastError
		case domain.TriggerWatch:
			tv.Watch, tv.LastChangeAt = t.Watch, t.State.LastChangeAt
			tv.LastCheckAt, tv.LastError = t.State.LastCheckAt, t.State.LastError
		}
		v.Triggers = append(v.Triggers, tv)
	}
	return v
}

// triggerArg is a trigger as a bot writes it.
type triggerArg struct {
	ID       string             `json:"id"`
	Type     domain.TriggerType `json:"type"`
	Schedule *scheduleArg       `json:"schedule"`
	Watch    *watchArg          `json:"watch"`
	Event    *eventArg          `json:"event"`
	Paused   bool               `json:"paused"`
}

type watchArg struct {
	Kind          string          `json:"kind"`
	URL           string          `json:"url"`
	Selector      string          `json:"selector"`
	Contains      string          `json:"contains"`
	Command       string          `json:"command"`
	Path          string          `json:"path"`
	Connection    string          `json:"connection"`
	Tool          string          `json:"tool"`
	Arguments     json.RawMessage `json:"arguments"`
	EveryMinutes  int64           `json:"everyMinutes"`
	PostNoChanges bool            `json:"postNoChanges"`
}

// resolveTriggers turns the arguments into triggers for bot (the routine's
// bot) and checks that the bot may use each source.
func (p *Provider) resolveTriggers(ctx context.Context, bot domain.Bot, args []triggerArg, loc *time.Location) ([]domain.Trigger, error) {
	out := make([]domain.Trigger, 0, len(args))
	for i, a := range args {
		t := domain.Trigger{ID: a.ID, Type: a.Type, Paused: a.Paused}
		n := i + 1
		switch a.Type {
		case domain.TriggerSchedule:
			if a.Schedule == nil {
				return nil, fmt.Errorf("trigger %d: a schedule trigger needs \"schedule\"", n)
			}
			sc, err := a.Schedule.resolve(loc)
			if err != nil {
				return nil, fmt.Errorf("trigger %d: %v", n, err)
			}
			t.Schedule = &sc
		case domain.TriggerWebhook:
		case domain.TriggerWatch:
			if a.Watch == nil {
				return nil, fmt.Errorf("trigger %d: a watch trigger needs \"watch\"", n)
			}
			w := a.Watch
			src := domain.WatchSource{Kind: w.Kind, URL: w.URL, Selector: w.Selector, Contains: w.Contains,
				Command: w.Command, Path: w.Path, Tool: w.Tool, Arguments: w.Arguments}
			switch w.Kind {
			case domain.WatchURL:
				if !bot.Permissions.Network && !bot.Permissions.Shell {
					return nil, fmt.Errorf("trigger %d: @%s may not use the network, so it cannot watch a web page", n, bot.Handle)
				}
			case domain.WatchCommand:
				if !bot.Permissions.Shell {
					return nil, fmt.Errorf("trigger %d: @%s may not use the shell, so it cannot watch a command", n, bot.Handle)
				}
			case domain.WatchMCP:
				c, err := p.findConnection(ctx, bot, w.Connection)
				if err != nil {
					return nil, fmt.Errorf("trigger %d: %v", n, err)
				}
				src.ConnectionID = c.ID
			}
			every := w.EveryMinutes * 60
			t.Watch = &domain.WatchConfig{Source: src, EverySeconds: every, PostNoChanges: w.PostNoChanges}
		case domain.TriggerEvent:
			e, err := p.resolveEvent(ctx, bot, a.Event)
			if err != nil {
				return nil, fmt.Errorf("trigger %d: %v", n, err)
			}
			t.Event = &e
		default:
			return nil, fmt.Errorf("trigger %d: type must be schedule, webhook, watch or event", n)
		}
		out = append(out, t)
	}
	return out, nil
}

// findConnection finds one of the bot's connections by id or name.
func (p *Provider) findConnection(ctx context.Context, bot domain.Bot, ref string) (domain.Connection, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return domain.Connection{}, errors.New("a connection watch needs \"connection\" (its name or id)")
	}
	conns, err := p.Store.Connections(ctx)
	if err != nil {
		return domain.Connection{}, err
	}
	for _, c := range conns {
		if (c.ID == ref || strings.EqualFold(c.Name, ref)) && domain.ConnectionAttached(c, bot) {
			return c, nil
		}
	}
	return domain.Connection{}, fmt.Errorf("@%s has no connection %q", bot.Handle, ref)
}

// askForCommands asks the user, every time and without rules, before a
// routine gets a watch that runs a new shell command unattended.
func (p *Provider) askForCommands(ctx context.Context, call tools.Call, routineName string, old, ts []domain.Trigger) error {
	known := map[string]bool{}
	for _, t := range old {
		if t.Watch != nil && t.Watch.Source.Kind == domain.WatchCommand {
			known[strings.TrimSpace(t.Watch.Source.Command)] = true
		}
	}
	for _, t := range ts {
		if t.Watch == nil || t.Watch.Source.Kind != domain.WatchCommand {
			continue
		}
		cmd := strings.TrimSpace(t.Watch.Source.Command)
		if known[cmd] {
			continue
		}
		every := time.Duration(t.Watch.EverySeconds) * time.Second
		if every <= 0 {
			every = routines.DefaultWatchEvery
		}
		d := p.Approvals.Ask(ctx, approvals.Request{BotID: call.BotID, TurnID: p.Engine.TurnOf(ctx, call), Kind: "execute", Server: "acorn",
			Tool: "routine_watch_command", Title: fmt.Sprintf("Run a command every %d minutes for “%s”: %s", int(every.Minutes()), routineName, domain.Truncate(cmd, 80)),
			Input: domain.MustJSON(map[string]any{"command": cmd, "routine": routineName}), Preview: cmd,
			Because: &domain.ApprovalBecause{Kind: domain.BecauseTool, Text: "A command that runs without you always asks."},
			Options: allowOrDeny})
		if !d.Allowed {
			return errors.New(denied(d, "The user did not allow a watch that runs this command.", "Nobody answered the approval request in time, so the watch was not made."))
		}
		known[cmd] = true
	}
	return nil
}

// scheduleArg is a schedule as a bot writes it: like domain.Schedule, but
// the time zone may be left out (the user's zone is meant) and "at" may be
// a local time without an offset.
type scheduleArg struct {
	Type         string `json:"type"`
	Cron         string `json:"cron"`
	Timezone     string `json:"timezone"`
	EverySeconds int64  `json:"everySeconds"`
	At           string `json:"at"`
}

var localTimeLayouts = []string{"2006-01-02T15:04:05", "2006-01-02T15:04", "2006-01-02 15:04:05", "2006-01-02 15:04"}

// resolve turns the argument into a schedule. userLoc is the user's zone.
func (a scheduleArg) resolve(userLoc *time.Location) (domain.Schedule, error) {
	s := domain.Schedule{Type: a.Type, Cron: strings.TrimSpace(a.Cron), Timezone: strings.TrimSpace(a.Timezone), EverySeconds: a.EverySeconds}
	loc := userLoc
	if s.Timezone != "" {
		l, err := time.LoadLocation(s.Timezone)
		if err != nil {
			return s, fmt.Errorf("unknown time zone %q: use an IANA name like Europe/Berlin, or leave timezone out for the user's zone", s.Timezone)
		}
		loc = l
	}
	switch s.Type {
	case domain.ScheduleCron:
		if s.Timezone == "" {
			s.Timezone = usertz.Label(userLoc)
		}
	case domain.ScheduleOnce:
		s.Timezone = ""
		at := strings.TrimSpace(a.At)
		if at == "" {
			return s, errors.New("a one-time schedule needs \"at\", for example 2026-12-24T09:00")
		}
		t, err := time.Parse(time.RFC3339, at)
		if err != nil {
			for _, layout := range localTimeLayouts {
				if t, err = time.ParseInLocation(layout, at, loc); err == nil {
					break
				}
			}
		}
		if err != nil {
			return s, fmt.Errorf("cannot read the time %q: write it like 2026-12-24T09:00 (local time) or 2026-12-24T09:00:00+01:00", at)
		}
		t = t.UTC()
		s.At = &t
	default:
		s.Timezone = ""
	}
	return s, nil
}

// triggerNotes adds what the bot should know about webhooks and watches.
func triggerNotes(r domain.Routine) string {
	var b strings.Builder
	for _, t := range r.Triggers {
		switch t.Type {
		case domain.TriggerWebhook:
			if t.Webhook != nil {
				b.WriteString(" Webhook address: " + t.Webhook.URL + " (POST; the user finds its secret key and a curl example in the app under Routines).")
			}
		case domain.TriggerEvent:
			b.WriteString(" " + t.HumanText + ": only what happens from now on starts a run.")
		case domain.TriggerWatch:
			b.WriteString(" " + t.HumanText + ": the first check only stores what it sees; a later change starts a run.")
		}
	}
	return b.String()
}

// nextRunText says when a routine runs next, in the user's time.
func nextRunText(r domain.Routine, loc *time.Location) string {
	if r.NextRunAt == nil {
		for _, t := range r.Triggers {
			if t.Type != domain.TriggerSchedule && r.Enabled {
				return "It has no scheduled time."
			}
		}
		return "It will not run: the time is in the past or the routine is off."
	}
	return "Next run: " + r.NextRunAt.In(loc).Format("Monday 2006-01-02 15:04") + " " + usertz.Label(loc) + "."
}

type routineUpdateArgs struct {
	ID       string        `json:"id"`
	Name     *string       `json:"name"`
	Prompt   *string       `json:"prompt"`
	Schedule *scheduleArg  `json:"schedule"`
	Triggers *[]triggerArg `json:"triggers"`
	Enabled  *bool         `json:"enabled"`
	Notify   *string       `json:"notify"`
	optionArgs
}

func (p *Provider) routineTools(ctx context.Context, self domain.Bot) []tools.Tool {
	type listArgs struct {
		Bot string `json:"bot"`
	}
	type idArgs struct {
		ID string `json:"id"`
	}
	zone := usertz.Label(usertz.Location(ctx, p.Store))
	scheduleSchema := map[string]any{"type": "object",
		"description": "One of: {type: \"cron\", cron: \"0 8 * * 1-5\"}, {type: \"interval\", everySeconds: 3600}, {type: \"once\", at: \"2026-12-24T09:00\"}. Clock times are in the user's time zone (" + zone + ") unless you give another.",
		"properties": map[string]any{"type": tools.Enum("cron, interval or once", "cron", "interval", "once"),
			"cron":         tools.Str("5-field cron: minute hour day-of-month month day-of-week, in the time zone below"),
			"timezone":     tools.Str("IANA time zone for cron and for an \"at\" without offset. Leave it out for the user's time zone (" + zone + "); set it only when the user names another zone."),
			"everySeconds": tools.Num("Interval in seconds (min 60)"),
			"at":           tools.Str("Time for once: local time like 2026-12-24T09:00 (user's time zone), or RFC 3339 with an offset")},
		"required": []string{"type"}}
	watchSchema := map[string]any{"type": "object",
		"description": "What to watch. It is checked every everyMinutes (at least 5, default 10) without any model call; only a change starts a run, which gets what changed after the prompt. The first check only stores what it sees.",
		"properties": map[string]any{
			"kind":          tools.Enum("url: a web page or address; command: a shell command's output (in your sandbox and home folder; a non-zero exit is a failed check); file: a file or folder in your home folder; mcp: a tool of one of your connections", "url", "command", "file", "mcp"),
			"url":           tools.Str("For url: the address (http or https)."),
			"selector":      tools.Str("For url: optional CSS selector; only the text of the matching elements counts."),
			"contains":      tools.Str("Optional: only lines that contain this text count."),
			"command":       tools.Str("For command: the shell command. The user is always asked before such a watch is made."),
			"path":          tools.Str("For file: a path in your home folder, e.g. notes/todo.md or reports/"),
			"connection":    tools.Str("For mcp: the connection's name or id."),
			"tool":          tools.Str("For mcp: the tool name."),
			"arguments":     map[string]any{"type": "object", "description": "For mcp: the tool's arguments."},
			"everyMinutes":  tools.Num("How often to check, in minutes (min 5, default 10)."),
			"postNoChanges": tools.Flag("Write \"no changes\" in the chat after a check that found none (default false)."),
		}, "required": []string{"kind"}}
	triggersSchema := map[string]any{"type": "array",
		"description": "What starts the routine (instead of schedule; you can combine several). Each is {type: \"schedule\", schedule: {...}}, {type: \"webhook\"} (an address other services POST to; the user finds its secret key in the app), {type: \"watch\", watch: {...}} or {type: \"event\", event: {...}} (something happens in an app; call event_sources first). In routine_update the list replaces all triggers: give the id of each trigger to keep (routine_list shows them), or its webhook gets a new address and key.",
		"items": map[string]any{"type": "object", "properties": map[string]any{
			"id":       tools.Str("Id of an existing trigger to keep (routine_update)."),
			"type":     tools.Enum("schedule, webhook, watch or event", "schedule", "webhook", "watch", "event"),
			"schedule": scheduleSchema,
			"watch":    watchSchema,
			"event":    eventSchema,
			"paused":   tools.Flag("Pause this trigger."),
		}, "required": []string{"type"}}}
	notifyEnum := tools.Enum("When to notify the user about the result: on_findings (default: only when the run finds something to tell, as in \"tell me only if …\"), always (reminders, and results the user asked to hear every time; a 4-hourly routine then notifies 6 times a day) or never", "always", "on_findings", "never")

	targetBot := func(ctx context.Context, botID, ref string) (string, error) {
		if ref == "" {
			return botID, nil
		}
		b, err := p.Bots.Get(ctx, ref)
		if err != nil {
			return "", err
		}
		if b.ID != botID && !self.Permissions.ManageBots {
			return "", errors.New("you can only manage your own routines")
		}
		return b.ID, nil
	}
	ownRoutine := func(ctx context.Context, botID, id string) (domain.Routine, error) {
		r, err := p.Routines.Get(ctx, id)
		if err != nil {
			return r, err
		}
		if r.BotID != botID && !self.Permissions.ManageBots {
			return r, errors.New("that routine belongs to another bot")
		}
		return r, nil
	}
	// changeable: the routines of the chief of staff follow its settings.
	changeable := func(ctx context.Context, botID, id string) (domain.Routine, error) {
		r, err := ownRoutine(ctx, botID, id)
		if err == nil && r.CreatedBy == domain.CreatedByChief {
			err = errors.New("Acorn keeps this routine for the chief of staff; the user changes it in the settings of the bot")
		}
		return r, err
	}
	return []tools.Tool{
		p.gated(tools.Tool{
			Name: "routine_create", Class: steers, Answer: tools.Clean,
			Description: "Make a routine: a prompt that runs for you later, regularly (schedule), when something happens in an app (event), when another service calls a webhook, or when something you watch changes. Write the prompt as an instruction to yourself. It does not run when it is made.",
			InputSchema: tools.Schema(withOptions(map[string]any{"name": tools.Str("Short name."), "prompt": tools.Str("What to do when it runs."),
				"schedule": scheduleSchema, "triggers": triggersSchema, "notify": notifyEnum, "bot": tools.Str("Other bot's @handle (needs manage bots permission).")}),
				"name", "prompt"),
			Handler: handler(func(ctx context.Context, call tools.Call, a routineCreateArgs) (tools.Result, error) {
				if p.inRoutineRun(ctx, call) {
					return tools.Error("Routines cannot create routines. Tell the user what you would schedule; they can ask you to create it in a normal message."), nil
				}
				bid, err := targetBot(ctx, call.BotID, a.Bot)
				if err != nil {
					return tools.Result{}, err
				}
				target, err := p.Store.Bot(ctx, bid)
				if err != nil {
					return tools.Result{}, err
				}
				loc := usertz.Location(ctx, p.Store)
				ts, err := p.startsOf(ctx, target, a.Schedule, a.Triggers, loc)
				if err != nil {
					return tools.Error(err.Error()), nil
				}
				opts, err := a.optionArgs.resolve(target, loc)
				if err != nil {
					return tools.Error(err.Error()), nil
				}
				if err := p.askForTriggers(ctx, call, a.Name, nil, ts); err != nil {
					return tools.Error(err.Error()), nil
				}
				r, err := p.Routines.Create(ctx, domain.RoutineInput{BotID: bid, Name: a.Name, Prompt: a.Prompt,
					Triggers: ts, Enabled: true, Notify: a.Notify, RoutineOptions: opts}, "bot")
				if err != nil {
					return tools.Result{}, err
				}
				p.routineWritten(ctx, call, r.ID)
				return tools.Text(fmt.Sprintf("Created routine %s (%s). %s Notify: %s.%s", r.ID, r.HumanSchedule, nextRunText(r, loc), r.Notify, triggerNotes(r))), nil
			}),
		}, argString("name"), p.newRoutine),
		{
			Name: "routine_list", Class: reads, Answer: tools.Kept,
			Description: "List routines (yours by default).",
			InputSchema: tools.Schema(tools.Props{"bot": tools.Str("Other bot's @handle.")}),
			Handler: handler(func(ctx context.Context, call tools.Call, a listArgs) (tools.Result, error) {
				bid := call.BotID
				if a.Bot != "" {
					b, err := p.Bots.Get(ctx, a.Bot)
					if err != nil {
						return tools.Result{}, err
					}
					bid = b.ID
				}
				rs, err := p.Routines.List(ctx, bid)
				if err != nil {
					return tools.Result{}, err
				}
				if len(rs) == 0 {
					return tools.Text("No routines."), nil
				}
				vs := make([]routineView, 0, len(rs))
				for _, r := range rs {
					vs = append(vs, viewRoutine(r))
				}
				return jsonResult(vs), nil
			}),
		},
		p.gated(tools.Tool{
			Name: "routine_update", Class: steers, Answer: tools.Kept,
			Description: "Change a routine: name, prompt, schedule (replaces the first schedule), triggers (replaces all triggers), enabled, notify, and the options beside, missed, endsAt, maxRuns, model (\"\" or 0 takes endsAt, model or maxRuns away).",
			InputSchema: tools.Schema(withOptions(map[string]any{"id": tools.Str("Routine id."), "name": tools.Str("New name."), "prompt": tools.Str("New prompt."),
				"schedule": scheduleSchema, "triggers": triggersSchema, "enabled": tools.Flag("Turn on or off."), "notify": notifyEnum}), "id"),
			Handler: handler(func(ctx context.Context, call tools.Call, a routineUpdateArgs) (tools.Result, error) {
				cur, err := changeable(ctx, call.BotID, a.ID)
				if err != nil {
					return tools.Result{}, err
				}
				loc := usertz.Location(ctx, p.Store)
				patch := domain.RoutinePatch{Name: a.Name, Prompt: a.Prompt, Enabled: a.Enabled, Notify: a.Notify}
				target, err := p.Store.Bot(ctx, cur.BotID)
				if err != nil {
					return tools.Result{}, err
				}
				if patch.RoutineOptionsPatch, err = a.optionArgs.patch(target, loc); err != nil {
					return tools.Error(err.Error()), nil
				}
				if a.Schedule != nil {
					sched, err := a.Schedule.resolve(loc)
					if err != nil {
						return tools.Error(err.Error()), nil
					}
					ts := withSchedule(cur.Triggers, sched)
					patch.Triggers = &ts
				}
				if a.Triggers != nil {
					if p.inRoutineRun(ctx, call) {
						return tools.Error("A routine run cannot change what starts routines. Tell the user what you would change; they can ask you in a normal message."), nil
					}
					ts, err := p.resolveTriggers(ctx, target, *a.Triggers, loc)
					if err != nil {
						return tools.Error(err.Error()), nil
					}
					name := cur.Name
					if a.Name != nil {
						name = *a.Name
					}
					if err := p.askForTriggers(ctx, call, name, cur.Triggers, ts); err != nil {
						return tools.Error(err.Error()), nil
					}
					patch.Triggers = &ts
				}
				r, err := p.Routines.Update(ctx, a.ID, patch)
				if err != nil {
					return tools.Result{}, err
				}
				if a.Name != nil || a.Prompt != nil {
					p.routineWritten(ctx, call, r.ID)
				}
				return tools.Text(fmt.Sprintf("Updated routine %s (%s). %s Notify: %s.%s", r.ID, r.HumanSchedule, nextRunText(r, loc), r.Notify, triggerNotes(r))), nil
			}),
		}, argString("id"), p.routineChanges),
		p.gated(tools.Tool{
			Name: "routine_delete", Class: deletes, Answer: tools.Clean,
			Description: "Delete a routine.",
			InputSchema: tools.Schema(tools.Props{"id": tools.Str("Routine id.")}, "id"),
			Handler: handler(func(ctx context.Context, call tools.Call, a idArgs) (tools.Result, error) {
				if _, err := changeable(ctx, call.BotID, a.ID); err != nil {
					return tools.Result{}, err
				}
				if err := p.Routines.Delete(ctx, a.ID); err != nil {
					return tools.Result{}, err
				}
				return tools.Text("Deleted."), nil
			}),
		}, argString("id"), nil),
		{
			Name: "routine_run", Class: works, Answer: tools.Clean,
			Description: "Run a routine now (it is queued after your current turn).",
			InputSchema: tools.Schema(tools.Props{"id": tools.Str("Routine id.")}, "id"),
			Handler: handler(func(ctx context.Context, call tools.Call, a idArgs) (tools.Result, error) {
				if _, err := ownRoutine(ctx, call.BotID, a.ID); err != nil {
					return tools.Result{}, err
				}
				run, err := p.Routines.RunNow(ctx, a.ID)
				if err != nil {
					return tools.Result{}, err
				}
				return tools.Text("Queued run " + run.ID + "."), nil
			}),
		},
		p.eventSourcesTool(),
		p.suggestTool(scheduleSchema, triggersSchema, notifyEnum),
	}
}

// startsOf turns a schedule and a list of triggers into the triggers of a
// new routine; it needs at least one.
func (p *Provider) startsOf(ctx context.Context, bot domain.Bot, schedule *scheduleArg, more []triggerArg, loc *time.Location) ([]domain.Trigger, error) {
	var ts []domain.Trigger
	if schedule != nil {
		sched, err := schedule.resolve(loc)
		if err != nil {
			return nil, err
		}
		ts = append(ts, domain.Trigger{Type: domain.TriggerSchedule, Schedule: &sched})
	}
	rest, err := p.resolveTriggers(ctx, bot, more, loc)
	if err != nil {
		return nil, err
	}
	if ts = append(ts, rest...); len(ts) == 0 {
		return nil, errors.New("Give a schedule or triggers: a routine needs something that starts it.")
	}
	return ts, nil
}

// routineWritten notes which session wrote the prompt of a routine.
func (p *Provider) routineWritten(ctx context.Context, call tools.Call, routineID string) {
	p.Approvals.PassMarks(ctx, p.Engine.PlaceOfCall(ctx, call).Session, domain.PromptSession(routineID), call.BotID)
}

// withSchedule gives the first schedule trigger of a list this schedule, or
// adds one.
func withSchedule(list []domain.Trigger, sched domain.Schedule) []domain.Trigger {
	list = slices.Clone(list)
	for i := range list {
		if list[i].Type == domain.TriggerSchedule {
			list[i].Schedule = &sched
			return list
		}
	}
	return append(list, domain.Trigger{Type: domain.TriggerSchedule, Schedule: &sched})
}
