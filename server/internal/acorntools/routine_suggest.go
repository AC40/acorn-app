package acorntools

import (
	"context"
	"encoding/json"
	"strings"

	"acorn/internal/domain"
	"acorn/internal/threads"
	"acorn/internal/tools"
	"acorn/internal/usertz"
)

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
		Name: "routine_suggest", Class: works, Answer: tools.Clean,
		Description: "Offer the user a routine as a card in the chat with Add, Edit and No thanks. Use it when you think a routine would help and the user did not ask for one (if they asked, use routine_create). Nothing is made until they press Add. Do not wait for the answer; you learn of it with their next message.",
		InputSchema: tools.Schema(withOptions(map[string]any{"name": tools.Str("Short name."), "prompt": tools.Str("What to do when it runs, as an instruction to yourself."),
			"reason": tools.Str("One short sentence for the user: why this would help."), "schedule": scheduleSchema, "triggers": triggersSchema, "notify": notifyEnum}),
			"name", "prompt", "reason"),
		Handler: handler(func(ctx context.Context, call tools.Call, a args) (tools.Result, error) {
			if p.inRoutineRun(ctx, call) {
				return tools.Error("A routine run cannot suggest routines. Say it in your answer if it matters."), nil
			}
			bot, at, err := p.callBot(ctx, call)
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
			it := domain.Item{ThreadID: bot.ThreadID, TurnID: domain.StrPtr(at.Turn), Kind: domain.KindRoutineSuggestion,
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
	items, err := p.Store.ItemsByKind(ctx, bot.ThreadID, []domain.ItemKind{domain.KindRoutineSuggestion}, 0, 30)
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
