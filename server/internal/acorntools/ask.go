package acorntools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"acorn/internal/approvals"
	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/pages"
	"acorn/internal/routines"
	"acorn/internal/store"
	"acorn/internal/tools"
	"acorn/internal/usertz"
)

// Tools that ask the user for something: an answer, or a secret.

// Limits of ask_user.
const (
	maxQuestions = 6
	maxOptions   = 12
)

type questionArg struct {
	Question string   `json:"question"`
	Options  []string `json:"options"`
	Multiple bool     `json:"multiple"`
}

type askArgs struct {
	questionArg
	Questions []questionArg `json:"questions"`
}

// asked checks the arguments and returns the questions.
func (a askArgs) asked() ([]domain.Question, error) {
	list := a.Questions
	if strings.TrimSpace(a.Question) != "" {
		list = append([]questionArg{a.questionArg}, list...)
	}
	if len(list) == 0 {
		return nil, errors.New("the question is empty")
	}
	if len(list) > maxQuestions {
		return nil, fmt.Errorf("at most %d questions at a time", maxQuestions)
	}
	out := make([]domain.Question, 0, len(list))
	for i, q := range list {
		text := strings.TrimSpace(q.Question)
		if text == "" {
			return nil, fmt.Errorf("question %d is empty", i+1)
		}
		if len(q.Options) > maxOptions {
			return nil, fmt.Errorf("at most %d options for a question", maxOptions)
		}
		dq := domain.Question{ID: fmt.Sprintf("q%d", i+1), Text: text, Multiple: q.Multiple, Options: []domain.ApprovalOption{}}
		for _, o := range q.Options {
			if o = strings.TrimSpace(o); o != "" {
				dq.Options = append(dq.Options, domain.ApprovalOption{ID: fmt.Sprintf("option_%d", len(dq.Options)+1), Name: o, Kind: "answer"})
			}
		}
		dq.Multiple = dq.Multiple && len(dq.Options) > 1
		out = append(out, dq)
	}
	return out, nil
}

func (p *Provider) askTools() []tools.Tool {
	question := func(extra map[string]any) map[string]any {
		m := map[string]any{
			"question": str("The question."),
			"options":  map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Possible answers (optional). The user can always write their own."},
			"multiple": boolean("The user may choose several options (default false)."),
		}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	return []tools.Tool{
		{
			Name: "ask_user", Kind: "acorn", Annotations: readOnly(),
			Description: "Ask the user and wait for the answer. Offer options when the answer is a choice; set multiple when several can be right. Put questions that belong together into one call (questions, at most 6) instead of asking one after the other. The user can answer with files and pictures. If the call ends before the user answers, the question stays open and the answer comes to you as a message. Use it only for a choice that is really the user's; do not use it in a routine run, where nobody is there to answer. Never ask for a password or key here: use secret_request.",
			InputSchema: obj(question(map[string]any{
				"questions": map[string]any{"type": "array", "description": "Several questions on one card, in place of question.", "items": obj(question(nil), "question")},
			})),
			Handler: handler(func(ctx context.Context, call tools.Call, a askArgs) (tools.Result, error) {
				qs, err := a.asked()
				if err != nil {
					return tools.Result{}, err
				}
				// One plain question keeps the form that every client knows.
				opts := qs[0].Options
				if len(opts) == 0 {
					opts = []domain.ApprovalOption{{ID: "reply", Name: "Reply", Kind: "text"}}
				}
				req := approvalsQuestion(call.BotID, p.turnOf(call), qs[0].Text, opts)
				if len(qs) > 1 || qs[0].Multiple {
					req.Questions = qs
				}
				if len(qs) > 1 {
					req.Title = fmt.Sprintf("%d questions: %s", len(qs), qs[0].Text)
					req.Options = []domain.ApprovalOption{{ID: "reply", Name: "Reply", Kind: "text"}}
				}
				d := p.Approvals.Ask(ctx, req)
				if !d.Allowed {
					if d.Outcome == approvals.OutcomeExpired {
						return tools.Text("The user did not answer in time."), nil
					}
					if d.Answer != "" {
						return tools.Text("The user dismissed the question and wrote: " + d.Answer), nil
					}
					return tools.Text("The user dismissed the question."), nil
				}
				sep := " "
				if len(qs) > 1 {
					sep = "\n"
				}
				res := tools.Text("The user answered:" + sep + engine.AnswerText(opts, d))
				res.Content = append(res.Content, p.attachments(ctx, call.BotID, d.Attachments)...)
				return res, nil
			}),
		},
		p.secretRequestTool(),
		p.secretKeepTool(),
	}
}

// attachments turns the files of an answer into tool content.
func (p *Provider) attachments(ctx context.Context, botID string, atts []domain.AttachmentRef) []tools.Content {
	if len(atts) == 0 || p.Attach == nil {
		return nil
	}
	bot, err := p.Store.Bot(ctx, botID)
	if err != nil {
		return nil
	}
	var out []tools.Content
	for _, b := range p.Attach(ctx, bot, atts) {
		switch b.Type {
		case "image":
			out = append(out, tools.Content{Type: "image", MimeType: b.MimeType, Data: b.Data})
		case "text":
			out = append(out, tools.Content{Type: "text", Text: strings.TrimSpace(b.Text)})
		}
	}
	return out
}

var secretNameRe = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,63}$`)

func (p *Provider) secretRequestTool() tools.Tool {
	type args struct {
		Name    string `json:"name"`
		Label   string `json:"label"`
		Reason  string `json:"reason"`
		URL     string `json:"url"`
		Replace bool   `json:"replace"`
	}
	return tools.Tool{
		Name: "secret_request", Kind: "acorn", Annotations: writes(),
		Description: "Ask the user for a password, token or key that you need. They type it on a secure card and it goes straight into the vault; you never see the value, only that it is there. Then use it by its name: {{secret:NAME}} in tool arguments, or `acorn secret run`. Never ask for such a value in the chat. If the call ends before the user answers, the request stays open and you get a message.",
		InputSchema: obj(map[string]any{
			"name":    str("Name of the secret in UPPER_SNAKE_CASE, e.g. GITHUB_TOKEN."),
			"label":   str("What it is, in a few words, e.g. \"GitHub token (read access)\"."),
			"reason":  str("One short sentence for the user: what you need it for."),
			"url":     str("Page where the user can make or find it (optional, https)."),
			"replace": boolean("Set when the stored value no longer works and the user must enter a new one."),
		}, "name", "reason"),
		Handler: handler(func(ctx context.Context, call tools.Call, a args) (tools.Result, error) {
			name := strings.TrimSpace(a.Name)
			if !secretNameRe.MatchString(name) {
				return tools.Result{}, errors.New("the name must be UPPER_SNAKE_CASE, for example GITHUB_TOKEN")
			}
			if a.URL != "" {
				if u, err := url.Parse(a.URL); err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
					return tools.Result{}, errors.New("url must be an https address")
				}
			}
			bot, err := p.Store.Bot(ctx, call.BotID)
			if err != nil {
				return tools.Result{}, err
			}
			old, err := p.Store.Secret(ctx, name)
			exists := err == nil
			switch {
			case err != nil && !errors.Is(err, store.ErrNotFound):
				return tools.Result{}, err
			case exists && !domain.SecretAllowed(old, bot):
				return tools.Text("There is already a secret named " + name + " that you may not use. Ask the user to allow it for you in Settings › Secrets, or choose another name."), nil
			case exists && !a.Replace:
				return tools.Text("The secret " + name + " is already there and you may use it by its name. If its value no longer works, call this again with replace: true."), nil
			}
			label := domain.Truncate(strings.TrimSpace(a.Label), 120)
			title := "Give the secret " + name
			if exists {
				title = "Enter a new value for the secret " + name
			}
			d := p.Approvals.Ask(ctx, approvals.Request{BotID: call.BotID, TurnID: p.turnOf(call), Kind: approvals.KindSecretRequest,
				Server: "acorn", Tool: "secret_request", Title: title, Reason: a.Reason,
				SecretRequest: &domain.SecretAsk{Name: name, Label: label, URL: a.URL, Replaces: exists},
				Options:       []domain.ApprovalOption{{ID: domain.DecisionDeny, Name: "Not now", Kind: domain.DecisionDeny}}})
			if d.Allowed {
				return tools.Text("The user saved the secret " + name + ". Use it by its name; you cannot read the value."), nil
			}
			msg := "The user did not give the secret."
			if d.Outcome == approvals.OutcomeExpired {
				msg = "The user did not answer in time."
			}
			if d.Answer != "" {
				msg += " They wrote: " + d.Answer
			}
			return tools.Text(msg), nil
		}),
	}
}

// --- the reason of a call ---

// withReason adds the optional argument "reason" to a tool that asks for
// approval. It is taken out again before the tool sees the arguments.
func withReason(schema json.RawMessage) json.RawMessage {
	var s map[string]any
	if json.Unmarshal(schema, &s) != nil {
		return schema
	}
	props, ok := s["properties"].(map[string]any)
	if !ok {
		return schema
	}
	if _, taken := props["reason"]; taken {
		return schema
	}
	props["reason"] = str("One short sentence for the user: why you do this. It is shown when they are asked to allow it.")
	return domain.MustJSON(s)
}

func takeReason(args json.RawMessage) (json.RawMessage, string) {
	var m map[string]json.RawMessage
	if json.Unmarshal(args, &m) != nil || m["reason"] == nil {
		return args, ""
	}
	var reason string
	_ = json.Unmarshal(m["reason"], &reason)
	delete(m, "reason")
	return domain.MustJSON(m), reason
}

// --- before and after ---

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
		{in.Permissions.Network, "use the web"}, {in.Permissions.MessageBots, "write to other bots"}} {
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
	c.add("It asks you", "", map[string]string{domain.PresetCareful: "Before everything that is more than reading", domain.PresetBalanced: "Before something is deleted or replaced",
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
