package acorntools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/pages"
	"acorn/internal/routines"
	"acorn/internal/store"
	"acorn/internal/tools"
	"acorn/internal/usertz"
)

const maxChangeText = 20000

// changeSet collects the fields that a call changes.
type changeSet []domain.ApprovalChange

func (c *changeSet) add(label, before, after string) {
	if before != after {
		*c = append(*c, domain.ApprovalChange{Label: label, Before: domain.Truncate(before, maxChangeText), After: domain.Truncate(after, maxChangeText)})
	}
}

func (c *changeSet) text(label, before string, after *string) {
	if after != nil {
		c.add(label, before, *after)
	}
}

// options shows which options of a routine change.
func (c *changeSet) options(before, after domain.RoutineOptions, loc *time.Location) {
	where := map[bool]string{false: "In the chat", true: "In a session of its own, next to the chat"}
	missed := func(s string) string {
		return map[string]string{domain.MissedSkip: "Skipped", domain.MissedTell: "Not run, you are told"}[s]
	}
	ends := func(o domain.RoutineOptions) string {
		var out []string
		if o.EndsAt != nil {
			out = append(out, o.EndsAt.In(loc).Format("Monday 2006-01-02 15:04"))
		}
		if o.MaxRuns > 0 {
			out = append(out, fmt.Sprintf("after %d runs", o.MaxRuns))
		}
		return orDefault(strings.Join(out, " or "), "Never")
	}
	model := func(o domain.RoutineOptions) string {
		if o.Brain == nil {
			return "The bot's own"
		}
		return engine.BrainLabel(*o.Brain)
	}
	c.add("Runs", where[before.Beside], where[after.Beside])
	c.add("Missed runs", orDefault(missed(before.Missed), "Run once, late"), orDefault(missed(after.Missed), "Run once, late"))
	c.add("Ends", ends(before), ends(after))
	c.add("Model", model(before), model(after))
	c.add("Knows its earlier reports", onOff(before.Remembers()), onOff(after.Remembers()))
}

func onOff(b bool) string {
	if b {
		return "On"
	}
	return "Off"
}

func (p *Provider) botChanges(ctx context.Context, call tools.Call) []domain.ApprovalChange {
	var a struct {
		Bot                      string
		Name, Role, Instructions *string
		Brain                    *domain.Brain
	}
	if json.Unmarshal(call.Args, &a) != nil {
		return nil
	}
	b, err := p.Bots.Get(ctx, a.Bot)
	if err != nil {
		return nil
	}
	var c changeSet
	c.text("Name", b.Name, a.Name)
	c.text("Role", b.Role, a.Role)
	c.text("Instructions", b.Instructions, a.Instructions)
	if a.Brain != nil {
		c.add("Brain", engine.BrainLabel(b.Brain), engine.BrainLabel(*a.Brain))
	}
	return c
}

func (p *Provider) groupChanges(ctx context.Context, call tools.Call) []domain.ApprovalChange {
	var a struct {
		Group      string
		Name       *string
		Members    []string
		MaxAnswers *int
	}
	if json.Unmarshal(call.Args, &a) != nil {
		return nil
	}
	g, err := p.findGroup(ctx, a.Group)
	if err != nil {
		return nil
	}
	handles := func(refs []string) string {
		out := make([]string, len(refs))
		for i, r := range refs {
			out[i] = r
			if b, err := p.Bots.Get(ctx, r); err == nil {
				out[i] = "@" + b.Handle
			}
		}
		return strings.Join(out, ", ")
	}
	var c changeSet
	c.text("Name", g.Name, a.Name)
	if len(a.Members) > 0 {
		c.add("Members", handles(g.MemberIDs), handles(a.Members))
	}
	if a.MaxAnswers != nil {
		c.add("Answers per message", fmt.Sprint(g.MaxAnswers), fmt.Sprint(*a.MaxAnswers))
	}
	return c
}

func notifyWords(n string) string {
	return map[string]string{domain.NotifyAlways: "Always", domain.NotifyOnFindings: "Only when there is something to tell", domain.NotifyNever: "Never"}[n]
}

func startsText(ts []domain.Trigger) string {
	lines := make([]string, 0, len(ts))
	for _, t := range ts {
		line := routines.TriggerText(t, nil)
		if t.Watch != nil && t.Watch.Source.Command != "" {
			line = "When the output of this command changes: " + t.Watch.Source.Command
		}
		if t.Paused {
			line += " (paused)"
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

// newRoutine shows a routine before it is made: what starts it, what it does.
func (p *Provider) newRoutine(ctx context.Context, call tools.Call) []domain.ApprovalChange {
	var a routineCreateArgs
	if json.Unmarshal(call.Args, &a) != nil {
		return nil
	}
	id := call.BotID
	if a.Bot != "" {
		id = a.Bot
	}
	bot, err := p.Bots.Get(ctx, id)
	if err != nil {
		return nil
	}
	loc := usertz.Location(ctx, p.Store)
	var ts []domain.Trigger
	if a.Schedule != nil {
		if sc, err := a.Schedule.resolve(loc); err == nil {
			ts = append(ts, domain.Trigger{Type: domain.TriggerSchedule, Schedule: &sc})
		}
	}
	if more, err := p.resolveTriggers(ctx, bot, a.Triggers, loc); err == nil {
		ts = append(ts, more...)
	}
	var c changeSet
	if bot.ID != call.BotID {
		c.add("For the bot", "", "@"+bot.Handle)
	}
	c.add("Starts", "", startsText(ts))
	c.add("Prompt", "", a.Prompt)
	if o, err := a.optionArgs.resolve(bot, loc); err == nil {
		c.options(domain.RoutineOptions{}, o, loc)
	}
	return c
}

func webWords(p domain.BotPermissions) string {
	switch {
	case p.Internet != domain.InternetSites:
		return "use the web"
	case len(p.Sites) == 0:
		return "open websites after you allow them"
	}
	return "open only " + strings.Join(p.Sites, ", ")
}

// newBot shows a bot before it is made, with the rights it really gets.
func (p *Provider) newBot(ctx context.Context, call tools.Call) []domain.ApprovalChange {
	var a botCreateArgs
	if json.Unmarshal(call.Args, &a) != nil {
		return nil
	}
	me, err := p.Bots.Get(ctx, call.BotID)
	if err != nil {
		return nil
	}
	var in domain.BotInput
	if p.limitChild(ctx, me, &in, a.Permissions, a.ApprovalPreset, a.ConnectionIDs, a.Secrets) != nil {
		return nil // the call will fail with a reason
	}
	var may []string
	for _, r := range []struct {
		on   bool
		text string
	}{{in.Permissions.ManageBots, "manage bots"}, {in.Permissions.UseComputer, "use your computer"}, {in.Permissions.Shell, "run commands"},
		{in.Permissions.Network, webWords(*in.Permissions)}, {in.Permissions.MessageBots, "write to other bots"}} {
		if r.on {
			may = append(may, r.text)
		}
	}
	names := func(ids []string, of func(string) string) string {
		out := make([]string, len(ids))
		for i, id := range ids {
			out[i] = of(id)
		}
		return strings.Join(out, ", ")
	}
	var c changeSet
	c.add("Role", "", a.Role)
	c.add("Instructions", "", a.Instructions)
	c.add("It may", "", orDefault(strings.Join(may, ", "), "only read and answer"))
	c.add("It asks you", "", map[domain.Preset]string{domain.PresetCareful: "Before everything that is more than reading", domain.PresetBalanced: "Before something is deleted or replaced",
		domain.PresetAutonomous: "Only before an email goes out or a bot is deleted"}[*in.ApprovalPreset])
	if in.ConnectionIDs != nil {
		c.add("Connections", "", names(*in.ConnectionIDs, func(id string) string {
			if x, err := p.Store.Connection(ctx, id); err == nil {
				return x.Name
			}
			return id
		}))
	}
	if in.SecretIDs.Set && !in.SecretIDs.Null {
		all, _ := p.Store.Secrets(ctx)
		c.add("Secrets", "", names(in.SecretIDs.Value, func(id string) string {
			for _, s := range all {
				if s.ID == id {
					return s.Name
				}
			}
			return id
		}))
	}
	return c
}

func orDefault(s, d string) string {
	if s == "" {
		return d
	}
	return s
}

func (p *Provider) routineChanges(ctx context.Context, call tools.Call) []domain.ApprovalChange {
	var a routineUpdateArgs
	if json.Unmarshal(call.Args, &a) != nil {
		return nil
	}
	cur, err := p.Routines.Get(ctx, a.ID)
	if err != nil {
		return nil
	}
	bot, err := p.Store.Bot(ctx, cur.BotID)
	if err != nil {
		return nil
	}
	loc := usertz.Location(ctx, p.Store)
	var c changeSet
	c.text("Name", cur.Name, a.Name)
	c.text("Prompt", cur.Prompt, a.Prompt)
	after := slices.Clone(cur.Triggers)
	if a.Schedule != nil {
		if sc, err := a.Schedule.resolve(loc); err == nil {
			i := slices.IndexFunc(after, func(t domain.Trigger) bool { return t.Type == domain.TriggerSchedule })
			if i < 0 {
				after = append(after, domain.Trigger{Type: domain.TriggerSchedule})
				i = len(after) - 1
			}
			after[i].Schedule = &sc
		}
	}
	if a.Triggers != nil {
		if ts, err := p.resolveTriggers(ctx, bot, *a.Triggers, loc); err == nil {
			after = ts
		}
	}
	c.add("Starts", startsText(cur.Triggers), startsText(after))
	if a.Enabled != nil {
		c.add("Switched on", onOff(cur.Enabled), onOff(*a.Enabled))
	}
	if a.Notify != nil {
		c.add("Tells you", notifyWords(cur.Notify), notifyWords(*a.Notify))
	}
	if p, err := a.optionArgs.patch(bot, loc); err == nil {
		o := cur.RoutineOptions
		p.Apply(&o)
		c.options(cur.RoutineOptions, o, loc)
	}
	return c
}

func (p *Provider) pageWriteChanges(ctx context.Context, call tools.Call) []domain.ApprovalChange {
	var a pageWriteArgs
	if json.Unmarshal(call.Args, &a) != nil {
		return nil
	}
	name := strings.TrimSpace(a.Name)
	if name == "" {
		name = pages.NameFrom(a.Title)
	}
	cur, err := p.Store.PageByName(ctx, call.BotID, name)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil
	}
	var c changeSet
	if err == nil {
		c.add("Title", cur.Title, strings.TrimSpace(a.Title))
	}
	c.add("Content", domain.Deref(cur.Content), a.Content) // a new page has nothing before
	return c
}

func (p *Provider) pageUpdateChanges(ctx context.Context, call tools.Call) []domain.ApprovalChange {
	var a pageUpdateArgs
	if json.Unmarshal(call.Args, &a) != nil {
		return nil
	}
	cur, err := p.Store.PageByName(ctx, call.BotID, a.Name)
	if err != nil {
		return nil
	}
	next, err := pages.Apply(cur, pages.UpdateInput{Name: a.Name, Title: a.Title, Edits: a.Edits, Section: a.Section, SectionContent: a.Content})
	if err != nil {
		return nil // the call itself will say what is wrong
	}
	var c changeSet
	c.add("Title", cur.Title, next.Title)
	c.add("Content", domain.Deref(cur.Content), domain.Deref(next.Content))
	return c
}
