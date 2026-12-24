package acorntools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"acorn/internal/domain"
	"acorn/internal/threads"
	"acorn/internal/tools"
	"acorn/internal/usertz"
)

// optionArgs are the optional settings of a routine as a bot writes them.
type optionArgs struct {
	Beside   *bool   `json:"beside"`
	Missed   *string `json:"missed"`
	EndsAt   *string `json:"endsAt"`
	MaxRuns  *int    `json:"maxRuns"`
	Remember *bool   `json:"remember"`
	Model    *string `json:"model"`
}

func withOptions(props map[string]any) map[string]any {
	props["beside"] = boolean("Run in a session of its own next to the chat, so the chat stays free while it works. The run does not see the chat; its result still goes into the chat. Default false.")
	props["missed"] = enum("What happens with runs that were due while the server was off: run_once (default) runs once, late; skip waits for the next time; tell does not run and tells the user", domain.MissedRunOnce, domain.MissedSkip, domain.MissedTell)
	props["endsAt"] = str("When the routine ends: local time like 2026-12-24T09:00, or a date like 2026-12-24 (to the end of that day). Leave it out for no end.")
	props["maxRuns"] = num("End after this many runs. Leave it out for no limit.")
	props["remember"] = boolean("Give each run what earlier runs reported, so that nothing is reported twice. Default true.")
	props["model"] = str("Model of the runs, when the user names one that is not yours (an id of your own agent, for example \"haiku\"). Leave it out for your own model.")
	return props
}

// endTime reads an end date in the user's zone; a bare date means the end
// of that day.
func endTime(s string, loc *time.Location) (time.Time, error) {
	s = strings.TrimSpace(s)
	if d, err := time.ParseInLocation("2006-01-02", s, loc); err == nil {
		return d.AddDate(0, 0, 1).Add(-time.Minute).UTC(), nil
	}
	sc, err := scheduleArg{Type: domain.ScheduleOnce, At: s}.resolve(loc)
	if err != nil {
		return time.Time{}, fmt.Errorf("cannot read endsAt %q: write it like 2026-12-24 or 2026-12-24T09:00", s)
	}
	return *sc.At, nil
}

func modelBrain(bot domain.Bot, model string) domain.Brain {
	b := bot.Brain
	b.Model = strings.TrimSpace(model)
	return b
}

func (a optionArgs) resolve(bot domain.Bot, loc *time.Location) (domain.RoutineOptions, error) {
	o := domain.RoutineOptions{Beside: domain.Deref(a.Beside), Missed: domain.Deref(a.Missed), MaxRuns: domain.Deref(a.MaxRuns), Remember: a.Remember}
	if s := domain.Deref(a.EndsAt); strings.TrimSpace(s) != "" {
		at, err := endTime(s, loc)
		if err != nil {
			return o, err
		}
		o.EndsAt = &at
	}
	if m := domain.Deref(a.Model); strings.TrimSpace(m) != "" {
		o.Brain = domain.Ptr(modelBrain(bot, m))
	}
	return o, nil
}

func (a optionArgs) patch(bot domain.Bot, loc *time.Location) (domain.RoutineOptionsPatch, error) {
	p := domain.RoutineOptionsPatch{Beside: a.Beside, Missed: a.Missed, Remember: a.Remember}
	if a.MaxRuns != nil {
		p.MaxRuns = domain.Some(*a.MaxRuns)
	}
	if a.EndsAt != nil {
		p.EndsAt = domain.Optional[time.Time]{Set: true, Null: true}
		if strings.TrimSpace(*a.EndsAt) != "" {
			at, err := endTime(*a.EndsAt, loc)
			if err != nil {
				return p, err
			}
			p.EndsAt = domain.Some(at)
		}
	}
	if a.Model != nil {
		p.Brain = domain.Optional[domain.Brain]{Set: true, Null: true}
		if strings.TrimSpace(*a.Model) != "" {
			p.Brain = domain.Some(modelBrain(bot, *a.Model))
		}
	}
	return p, nil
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

// suggestTool offers a routine as a card. Nothing is made until the user
// presses Add, so a watched command needs no approval of its own here: the
// card shows the command.
func (p *Provider) suggestTool(scheduleSchema, triggersSchema, notifyEnum map[string]any) tools.Tool {
	type args struct {
		Name     string       `json:"name"`
		Prompt   string       `json:"prompt"`
		Reason   string       `json:"reason"`
		Schedule *scheduleArg `json:"schedule"`
		Triggers []triggerArg `json:"triggers"`
		Notify   string       `json:"notify"`
		optionArgs
	}
	return tools.Tool{
		Name: "routine_suggest", Kind: "acorn", Annotations: writes(),
		Description: "Offer the user a routine as a card in the chat with Add, Edit and No thanks. Use it when you think a routine would help and the user did not ask for one (if they asked, use routine_create). Nothing is made until they press Add. Do not wait for the answer; you learn of it with their next message.",
		InputSchema: obj(withOptions(map[string]any{"name": str("Short name."), "prompt": str("What to do when it runs, as an instruction to yourself."),
			"reason": str("One short sentence for the user: why this would help."), "schedule": scheduleSchema, "triggers": triggersSchema, "notify": notifyEnum}),
			"name", "prompt", "reason"),
		Handler: handler(func(ctx context.Context, call tools.Call, a args) (tools.Result, error) {
			if p.Messenger != nil && p.Messenger.CurrentTrigger(p.sessionKey(ctx, call)) == "routine" {
				return tools.Error("A routine run cannot suggest routines. Say it in your answer if it matters."), nil
			}
			if p.Threads == nil {
				return tools.Error("Suggestions are not available on this server."), nil
			}
			bot, _, err := p.callBot(ctx, call)
			if err != nil {
				return tools.Result{}, err
			}
			loc := usertz.Location(ctx, p.Store)
			ts, err := p.startsOf(ctx, bot, a.Schedule, a.Triggers, loc)
			if err != nil {
				return tools.Error(err.Error()), nil
			}
			opts, err := a.optionArgs.resolve(bot, loc)
			if err != nil {
				return tools.Error(err.Error()), nil
			}
			in := domain.RoutineInput{BotID: bot.ID, Name: strings.TrimSpace(a.Name), Prompt: strings.TrimSpace(a.Prompt), Triggers: ts,
				Enabled: true, Notify: a.Notify, RoutineOptions: opts}
			if in.Notify == "" {
				in.Notify = domain.NotifyOnFindings
			}
			when, err := p.Routines.Check(ctx, in)
			if err != nil {
				return tools.Error(err.Error()), nil
			}
			if msg := p.suggestedBefore(ctx, bot, in.Name); msg != "" {
				return tools.Error(msg), nil
			}
			it := domain.Item{ThreadID: bot.ThreadID, TurnID: domain.StrPtr(p.turnOf(call)), Kind: domain.KindRoutineSuggestion,
				Author: threads.BotAuthor(bot), Status: domain.ItemDone, Text: domain.Ptr("Suggested routine: " + in.Name + " (" + when + ")"),
				Data: domain.MustJSON(domain.RoutineSuggestionData{Routine: in, WhenText: when, Reason: strings.TrimSpace(a.Reason),
					State: domain.SuggestionOpen})}
			if err := p.Threads.Create(ctx, &it); err != nil {
				return tools.Result{}, err
			}
			return tools.Text("The user sees the card \"" + in.Name + "\" (" + when + ") with Add, Edit and No thanks. Add makes the routine at once, a watched command included: nothing more is asked. Do not repeat its content and do not wait for the answer."), nil
		}),
	}
}

// suggestedBefore says why a routine must not be suggested (again).
func (p *Provider) suggestedBefore(ctx context.Context, bot domain.Bot, name string) string {
	if rs, err := p.Store.Routines(ctx, bot.ID); err == nil {
		for _, r := range rs {
			if strings.EqualFold(r.Name, name) {
				return "You already have a routine named \"" + name + "\". Change it with routine_update when the user wants that."
			}
		}
	}
	items, err := p.Store.ItemsByKind(ctx, bot.ThreadID, []string{domain.KindRoutineSuggestion}, 0, 30)
	if err != nil {
		return ""
	}
	for _, it := range items {
		var d domain.RoutineSuggestionData
		if json.Unmarshal(it.Data, &d) != nil || !strings.EqualFold(d.Routine.Name, name) {
			continue
		}
		switch d.State {
		case domain.SuggestionOpen:
			return "The card for this routine is already in the chat and waits for the user."
		case domain.SuggestionDismissed:
			return "The user already said no to this routine. Do not suggest it again."
		}
	}
	return ""
}
