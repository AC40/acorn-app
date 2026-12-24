package acorntools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"acorn/internal/approvals"
	"acorn/internal/auth"
	"acorn/internal/bots"
	"acorn/internal/domain"
	"acorn/internal/memory"
	"acorn/internal/outside"
	"acorn/internal/routines"
	"acorn/internal/tools"
	"acorn/internal/usertz"
)

type timeDuration = time.Duration

// --- memory ---

func (p *Provider) memoryTools() []tools.Tool {
	type saveArgs struct {
		Content string `json:"content"`
		Kind    string `json:"kind"`
		Shared  bool   `json:"shared"`
		From    string `json:"from"`
	}
	type searchArgs struct {
		Query string `json:"query"`
	}
	type idArgs struct {
		ID string `json:"id"`
	}
	type updateArgs struct {
		ID      string `json:"id"`
		Content string `json:"content"`
		From    string `json:"from"`
	}
	view := func(m domain.Memory) map[string]any {
		v := map[string]any{"id": m.ID, "kind": m.Kind, "content": m.Content, "pinned": m.Pinned,
			"shared": m.BotID == nil, "updatedAt": m.UpdatedAt}
		if m.Source == domain.SourceOutside {
			v["saidBy"] = m.SaidBy
		}
		if m.Over != "" {
			v["newerThan"] = m.Over
		}
		if m.Past != "" {
			v["earlier"] = strings.Split(m.Past, "\n")
		}
		return v
	}
	// reads notes that the session gets words of other people from a memory: a
	// mail must not lose its mark on the way through here.
	reads := func(ctx context.Context, call tools.Call, ms []domain.Memory) {
		if p.Approvals == nil {
			return
		}
		for _, who := range append(memory.SaidBy(ms), memory.PastSaidBy(ms)...) {
			p.Approvals.MarkOutside(ctx, outside.Source{Kind: "memory", Label: "What it remembers from " + who, BotID: call.BotID, TurnID: p.turnOf(call)})
		}
	}
	views := func(ms []domain.Memory) []map[string]any {
		out := make([]map[string]any, 0, len(ms))
		for _, m := range ms {
			out = append(out, view(m))
		}
		return out
	}
	own := func(ctx context.Context, botID, id string) (domain.Memory, error) {
		m, err := p.Memory.Get(ctx, id)
		if err != nil {
			return m, err
		}
		if m.BotID != nil && *m.BotID != botID {
			return m, errors.New("that memory belongs to another bot")
		}
		return m, nil
	}
	return []tools.Tool{
		{
			Name: "memory_save", Kind: "acorn", Annotations: writes(),
			Description: "Remember something for later: facts, preferences, decisions, people, how-tos. kind \"core\" is always shown to you; \"fact\" (default) and \"episode\" are found with memory_search. shared: true makes it visible to all bots. from: who says so, when you have it from a mail, a page or another text.",
			InputSchema: obj(map[string]any{
				"content": str("What to remember, as one self-contained statement. Of a person: the name, and what they are to the user or to somebody they know."),
				"kind":    enum("core, fact or episode", "core", "fact", "episode"),
				"shared":  boolean("Share with all bots (default false)."),
				"from":    str("Only for something you read: who says it, with name and address, e.g. \"Anna Berg <anna@example.com>\"."),
			}, "content"),
			Handler: handler(func(ctx context.Context, call tools.Call, a saveArgs) (tools.Result, error) {
				var err error
				by, no := p.origin(ctx, call, "memory_save", a.Content, a.From)
				if no != nil {
					return *no, nil
				}
				owner := call.BotID
				if a.Shared {
					owner = ""
				}
				if a.Content, err = p.Memory.StillForgotten(ctx, call.BotID, a.Content); err != nil {
					return tools.Result{}, err
				}
				m, err := p.Memory.Tell(ctx, memory.Said{BotID: owner, Kind: a.Kind, Content: a.Content, By: by})
				if err != nil {
					return tools.Result{}, err
				}
				return tools.Text("Saved memory " + m.ID + "."), nil
			}),
		},
		{
			Name: "memory_search", Kind: "acorn", Annotations: readOnly(),
			Description: "Search your memories (and shared ones) by words. saidBy means others said it, not the user; newerThan names the memory it is a newer report about: then the newer one is the current value. earlier is what it said before, and until when: never the answer to what is true now. Use it before answering questions about earlier conversations, people or preferences.",
			InputSchema: obj(map[string]any{"query": str("Words to search for.")}, "query"),
			Handler: handler(func(ctx context.Context, call tools.Call, a searchArgs) (tools.Result, error) {
				ms, err := p.Memory.Search(ctx, call.BotID, a.Query, 20)
				if err != nil {
					return tools.Result{}, err
				}
				if len(ms) == 0 {
					return tools.Text("No memories match."), nil
				}
				ms = p.Memory.WithReports(ctx, ms)
				reads(ctx, call, ms)
				return jsonResult(views(ms)), nil
			}),
		},
		{
			Name: "memory_list", Kind: "acorn", Annotations: readOnly(),
			Description: "List your memories, pinned and newest first.",
			InputSchema: obj(map[string]any{}),
			Handler: handler(func(ctx context.Context, call tools.Call, _ struct{}) (tools.Result, error) {
				ms, err := p.Memory.List(ctx, call.BotID, "")
				if err != nil {
					return tools.Result{}, err
				}
				if len(ms) > 100 {
					ms = ms[:100]
				}
				reads(ctx, call, ms)
				return jsonResult(views(ms)), nil
			}),
		},
		{
			Name: "memory_update", Kind: "acorn", Annotations: writes(),
			Description: "Correct a memory by id. Write only what is true now: Acorn keeps the old text with its date, as \"earlier\". from: who says so, when you have it from a mail, a page or another text.",
			InputSchema: obj(map[string]any{"id": str("Memory id."), "content": str("The corrected statement."), "from": str("Only for something you read: who says it, with name and address.")}, "id", "content"),
			Handler: handler(func(ctx context.Context, call tools.Call, a updateArgs) (tools.Result, error) {
				if _, err := own(ctx, call.BotID, a.ID); err != nil {
					return tools.Result{}, err
				}
				by, no := p.origin(ctx, call, "memory_update", a.Content, a.From)
				if no != nil {
					return *no, nil
				}
				content, err := p.Memory.StillForgotten(ctx, call.BotID, a.Content)
				if err != nil {
					return tools.Result{}, err
				}
				m, err := p.Memory.Correct(ctx, a.ID, content, by)
				if err != nil {
					return tools.Result{}, err
				}
				if m.ID != a.ID {
					return tools.Text("Kept as a newer report next to the old memory, as " + m.ID + "."), nil
				}
				return tools.Text("Updated."), nil
			}),
		},
		{
			Name: "memory_forget", Kind: "acorn", Annotations: writes(),
			Description: "Delete one memory by id, when it is wrong or there twice. When the user asks you to forget something, use forget_everywhere: this one leaves it in the chat, in files and in open work.",
			InputSchema: obj(map[string]any{"id": str("Memory id.")}, "id"),
			Handler: handler(func(ctx context.Context, call tools.Call, a idArgs) (tools.Result, error) {
				m, err := own(ctx, call.BotID, a.ID)
				if err != nil {
					return tools.Result{}, err
				}
				if p.Approvals != nil && !onlyRest(m.Content) {
					// Without the user, a text of others cannot make the bot
					// lose what they said. A report of others stays too, marked:
					// the chat, which may have used it, has to learn that it is over.
					if from, userTurn := p.Approvals.Reading(ctx, call.BotID, p.turnOf(call)); len(from) > 0 && (!userTurn || !p.userDrops(ctx, call, m, from)) {
						if strings.HasPrefix(m.Content, noLongerTrue) {
							return tools.Text("It is noted as over already. It stays until the user wants it gone."), nil
						}
						over, by := "This is over: done, dropped or no longer true.", from[len(from)-1]
						if m.Source == domain.SourceOutside {
							over = noLongerTrue + m.Content
							// Only the one who said it can take it back in their name.
							if a := outside.Senders([]string{by}); len(a) == 1 && slices.Contains(addresses.FindAllString(strings.ToLower(m.SaidBy), -1), a[0]) {
								by = m.SaidBy
							} else if m.SaidBy != "" {
								over += " (said by " + m.SaidBy + ")"
							}
						}
						if _, err := p.Memory.Correct(ctx, a.ID, over, by); err != nil {
							return tools.Result{}, err
						}
						return tools.Text("Noted as over."), nil
					}
				}
				if err := p.Memory.Forget(ctx, a.ID); err != nil {
					return tools.Result{}, err
				}
				return tools.Text("Forgotten."), nil
			}),
		},
	}
}

// routineWritten notes which session wrote the prompt of a routine.
func (p *Provider) routineWritten(ctx context.Context, call tools.Call, routineID string) {
	if p.Approvals != nil {
		p.Approvals.PassMarks(ctx, p.sessionKey(ctx, call), tools.RoutineMarks(routineID), call.BotID)
	}
}

var addresses = regexp.MustCompile(`[^\s<>()"',;]+@[^\s<>()"',;]+`)

// onlyRest: the user had the bot forget what this note was about, and it says
// nothing any more.
func onlyRest(note string) bool {
	return strings.Contains(note, memory.Gone) && len(strings.Fields(strings.ReplaceAll(note, memory.Gone, ""))) < 4
}

// noLongerTrue starts a report that a run has taken back.
const noLongerTrue = "No longer true: "

// --- bots ---

func botView(b domain.Bot) map[string]any {
	return map[string]any{"id": b.ID, "handle": "@" + b.Handle, "name": b.Name, "role": b.Role,
		"status": b.Status.State, "brain": b.Brain}
}

func (p *Provider) botTools(self domain.Bot) []tools.Tool {
	type msgArgs struct {
		To          string `json:"to"`
		Text        string `json:"text"`
		ExpectReply bool   `json:"expectReply"`
	}
	type replyArgs struct {
		ToItemID string `json:"toItemId"`
		Text     string `json:"text"`
	}

	type updateArgs struct {
		Bot          string        `json:"bot"`
		Name         *string       `json:"name"`
		Role         *string       `json:"role"`
		Instructions *string       `json:"instructions"`
		Brain        *domain.Brain `json:"brain"`
	}
	type botArgs struct {
		Bot string `json:"bot"`
	}
	brainSchema := map[string]any{"type": "object", "description": "Brain: {kind: \"acp\", agentId, model?} or {kind: \"api\", provider, model}. Default: your own brain.",
		"properties": map[string]any{"kind": enum("acp or api", "acp", "api"), "agentId": str("ACP agent id"),
			"provider": str("API provider id"), "model": str("Model id")}}

	out := []tools.Tool{{
		Name: "bots_list", Kind: "acorn", Annotations: readOnly(),
		Description: "List the other bots on this server with their handles and roles.",
		InputSchema: obj(map[string]any{}),
		Handler: handler(func(ctx context.Context, call tools.Call, _ struct{}) (tools.Result, error) {
			bs, err := p.Bots.List(ctx)
			if err != nil {
				return tools.Result{}, err
			}
			var vs []map[string]any
			for _, b := range bs {
				if b.ID != call.BotID {
					vs = append(vs, botView(b))
				}
			}
			if len(vs) == 0 {
				return tools.Text("There are no other bots."), nil
			}
			return jsonResult(vs), nil
		}),
	}}
	if self.Permissions.MessageBots {
		out = append(out,
			tools.Tool{
				Name: "bot_message", Kind: "acorn", Annotations: writes(),
				Description: "Send a message to another bot. With expectReply: true, their answer comes back to you as a new message in your thread (you do not need to wait).",
				InputSchema: obj(map[string]any{"to": str("The bot's @handle or id."), "text": str("The message."),
					"expectReply": boolean("Whether you want an answer (default false).")}, "to", "text"),
				Handler: handler(func(ctx context.Context, call tools.Call, a msgArgs) (tools.Result, error) {
					it, err := p.Messenger.SendBotMessage(tools.WithCall(ctx, call), call.BotID, a.To, a.Text, a.ExpectReply)
					if err != nil {
						return tools.Result{}, err
					}
					msg := "Sent (item " + it.ID + ")."
					if a.ExpectReply {
						msg += " The reply will arrive as a message in your thread."
					}
					return tools.Text(msg), nil
				}),
			},
			tools.Tool{
				Name: "bot_reply", Kind: "acorn", Annotations: writes(),
				Description: "Reply to a message from another bot by its item id. Normally your final answer is sent back automatically; use this to answer a different or earlier message.",
				InputSchema: obj(map[string]any{"toItemId": str("Item id of the bot message you answer."), "text": str("Your reply.")}, "toItemId", "text"),
				Handler: handler(func(ctx context.Context, call tools.Call, a replyArgs) (tools.Result, error) {
					if _, err := p.Messenger.BotReply(ctx, call.BotID, a.ToItemID, a.Text); err != nil {
						return tools.Result{}, err
					}
					return tools.Text("Reply sent."), nil
				}),
			})
	}
	if self.Permissions.ManageBots {
		out = append(out,
			p.gated(tools.Tool{
				Name: "bot_create", Kind: "acorn", Annotations: writes(),
				Description: "Create a new bot with its own thread, computer and memory.",
				InputSchema: obj(map[string]any{"name": str("Display name."), "role": str("Short role, e.g. \"Researcher\"."),
					"instructions": str("Standing instructions for the bot."), "brain": brainSchema,
					"avatar": map[string]any{"type": "object", "description": "Optional {shape, colors: [3 hex: middle, dark, light of one color], seed}. Shapes: " + strings.Join(domain.AvatarShapes, ", ") + "."},
					"permissions": map[string]any{"type": "object", "description": "Optional {manageBots, useComputer, shell, network, messageBots}. The new bot never gets a right you do not have.",
						"properties": map[string]any{"manageBots": boolean(""), "useComputer": boolean(""), "shell": boolean(""), "network": boolean(""), "messageBots": boolean("")}},
					"approvalPreset": enum("Optional. Never looser than your own preset.", domain.PresetCareful, domain.PresetBalanced, domain.PresetAutonomous),
					"connectionIds":  map[string]any{"type": "array", "items": str("Connection id"), "description": "Optional connections to attach; only ones you may use."},
					"secrets":        map[string]any{"type": "array", "items": str("Secret name"), "description": "Optional secret names the bot may use; only ones you may use. Default: the secrets you may use."}},
					"name", "role", "instructions"),
				Handler: handler(func(ctx context.Context, call tools.Call, a botCreateArgs) (tools.Result, error) {
					me, err := p.Bots.Get(ctx, call.BotID)
					if err != nil {
						return tools.Result{}, err
					}
					brain := me.Brain
					if a.Brain != nil {
						brain = *a.Brain
					}
					in := domain.BotInput{Name: &a.Name, Role: &a.Role, Instructions: &a.Instructions, Brain: &brain, Avatar: a.Avatar}
					if err := p.limitChild(ctx, me, &in, a.Permissions, a.ApprovalPreset, a.ConnectionIDs, a.Secrets); err != nil {
						return tools.Result{}, err
					}
					b, err := p.Bots.Create(auth.WithBot(ctx, call.BotID), in)
					if err != nil {
						return tools.Result{}, err
					}
					return tools.Text(fmt.Sprintf("Created @%s (%s).", b.Handle, b.ID)), nil
				}),
			}, argString("name"), p.newBot),
			p.gated(tools.Tool{
				Name: "bot_update", Kind: "acorn", Annotations: writes(),
				Description: "Change another bot's name, role, instructions or brain.",
				InputSchema: obj(map[string]any{"bot": str("@handle or id."), "name": str("New name."), "role": str("New role."),
					"instructions": str("New instructions (replaces the old ones)."), "brain": brainSchema}, "bot"),
				Handler: handler(func(ctx context.Context, call tools.Call, a updateArgs) (tools.Result, error) {
					b, err := p.Bots.Update(auth.WithBot(ctx, call.BotID), a.Bot, domain.BotInput{Name: a.Name, Role: a.Role, Instructions: a.Instructions, Brain: a.Brain})
					if err != nil {
						return tools.Result{}, err
					}
					return tools.Text("Updated @" + b.Handle + "."), nil
				}),
			}, argString("bot"), p.botChanges),
			p.gated(tools.Tool{
				Name: "bot_delete", Kind: "acorn", Annotations: destructive(),
				Description: "Delete a bot. The user can bring it back for 30 days (Settings › Backup & Storage › Deleted). The user is always asked first.",
				InputSchema: obj(map[string]any{"bot": str("@handle or id.")}, "bot"),
				Handler: handler(func(ctx context.Context, call tools.Call, a botArgs) (tools.Result, error) {
					b, err := p.Bots.Get(ctx, a.Bot)
					if err != nil {
						return tools.Result{}, err
					}
					if b.ID == call.BotID {
						return tools.Result{}, errors.New("a bot cannot delete itself")
					}
					if err := p.Bots.Delete(ctx, b.ID); err != nil {
						return tools.Result{}, err
					}
					return tools.Text("Deleted @" + b.Handle + "."), nil
				}),
			}, argString("bot")),
		)
	}
	return out
}

// presetStrictness orders approval presets: careful > balanced > autonomous.
func presetStrictness(p string) int {
	switch p {
	case domain.PresetCareful:
		return 2
	case domain.PresetAutonomous:
		return 0
	}
	return 1
}

// limitChild sets the rights of a bot that the bot me creates: at most
// me's own. Requested values (nil/"" = default) can only narrow them.
func (p *Provider) limitChild(ctx context.Context, me domain.Bot, in *domain.BotInput,
	perms *domain.BotPermissions, preset string, connIDs, secretNames *[]string) error {
	want := bots.DefaultPermissions()
	if perms != nil {
		want = *perms
	}
	mine := me.Permissions
	in.Permissions = &domain.BotPermissions{
		ManageBots:  want.ManageBots && mine.ManageBots,
		UseComputer: want.UseComputer && mine.UseComputer,
		Shell:       want.Shell && mine.Shell,
		Network:     want.Network && mine.Network,
		MessageBots: want.MessageBots && mine.MessageBots,
	}

	if preset == "" {
		preset = domain.PresetBalanced
	}
	if preset != domain.PresetCareful && preset != domain.PresetBalanced && preset != domain.PresetAutonomous {
		return errors.New("approvalPreset must be careful, balanced or autonomous")
	}
	myPreset := me.ApprovalPreset
	if myPreset == "" {
		myPreset = domain.PresetBalanced
	}
	if presetStrictness(myPreset) > presetStrictness(preset) {
		preset = myPreset
	}
	in.ApprovalPreset = &preset

	conns := []string{}
	if connIDs != nil && len(*connIDs) > 0 {
		all, err := p.Store.Connections(ctx)
		if err != nil {
			return err
		}
		for _, id := range *connIDs {
			ok := false
			for _, c := range all {
				if (c.ID == id || strings.EqualFold(c.Name, id)) && domain.ConnectionAttached(c, me) {
					conns, ok = append(conns, c.ID), true
					break
				}
			}
			if !ok {
				return fmt.Errorf("you may not give the connection %q to a new bot (it is not one of yours)", id)
			}
		}
	}
	in.ConnectionIDs = &conns

	all, err := p.Store.Secrets(ctx)
	if err != nil {
		return err
	}
	secrets := []string{}
	if secretNames == nil {
		for _, x := range all {
			if domain.SecretAllowed(x, me) {
				secrets = append(secrets, x.ID)
			}
		}
	} else {
		for _, n := range *secretNames {
			ok := false
			for _, x := range all {
				if (x.Name == n || x.ID == n) && domain.SecretAllowed(x, me) {
					secrets, ok = append(secrets, x.ID), true
					break
				}
			}
			if !ok {
				return fmt.Errorf("you may not give the secret %q to a new bot (it is not one of yours)", n)
			}
		}
	}
	in.SecretIDs = domain.Some(secrets)
	return nil
}

// --- routines ---

func routineView(r domain.Routine) map[string]any {
	ts := make([]map[string]any, 0, len(r.Triggers))
	for _, t := range r.Triggers {
		v := map[string]any{"id": t.ID, "type": t.Type, "text": t.HumanText, "paused": t.Paused}
		if t.State.PausedReason != nil {
			v["pausedReason"] = *t.State.PausedReason
		}
		switch t.Type {
		case domain.TriggerSchedule:
			v["schedule"] = t.Schedule
			v["nextRunAt"] = t.State.NextRunAt
		case domain.TriggerWebhook:
			if t.Webhook != nil {
				v["url"] = t.Webhook.URL
			}
		case domain.TriggerEvent:
			v["event"] = t.Event
			v["lastCheckAt"] = t.State.LastCheckAt
			v["lastEventAt"] = t.State.LastChangeAt
			if t.State.LastError != nil {
				v["lastError"] = *t.State.LastError
			}
		case domain.TriggerWatch:
			v["watch"] = t.Watch
			v["lastCheckAt"] = t.State.LastCheckAt
			v["lastChangeAt"] = t.State.LastChangeAt
			if t.State.LastError != nil {
				v["lastError"] = *t.State.LastError
			}
		}
		ts = append(ts, v)
	}
	return map[string]any{"id": r.ID, "name": r.Name, "prompt": r.Prompt, "triggers": ts,
		"whenText": r.HumanSchedule, "enabled": r.Enabled, "notify": r.Notify, "nextRunAt": r.NextRunAt,
		"lastRunAt": r.LastRunAt, "lastStatus": r.LastStatus, "running": r.Running, "botId": r.BotID,
		"options": r.RoutineOptions, "progress": r.RoutineProgress}
}

// triggerArg is a trigger as a bot writes it.
type triggerArg struct {
	ID       string       `json:"id"`
	Type     string       `json:"type"`
	Schedule *scheduleArg `json:"schedule"`
	Watch    *watchArg    `json:"watch"`
	Event    *eventArg    `json:"event"`
	Paused   bool         `json:"paused"`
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
		if known[cmd] || p.Approvals == nil {
			continue
		}
		turn := call.TurnID
		if turn == "" && p.Messenger != nil {
			turn = p.Messenger.CurrentTurn(p.sessionKey(ctx, call))
		}
		every := time.Duration(t.Watch.EverySeconds) * time.Second
		if every <= 0 {
			every = routines.DefaultWatchEvery
		}
		d := p.Approvals.Ask(ctx, approvals.Request{BotID: call.BotID, TurnID: turn, Kind: "execute", Server: "acorn",
			Tool: "routine_watch_command", Title: fmt.Sprintf("Run a command every %d minutes for “%s”: %s", int(every.Minutes()), routineName, domain.Truncate(cmd, 80)),
			Input: domain.MustJSON(map[string]any{"command": cmd, "routine": routineName}), Preview: cmd,
			Because: &domain.ApprovalBecause{Kind: domain.BecauseTool, Text: "A command that runs without you always asks."},
			Options: []domain.ApprovalOption{
				{ID: domain.DecisionAllowOnce, Name: "Allow", Kind: domain.DecisionAllowOnce},
				{ID: domain.DecisionDeny, Name: "Deny", Kind: domain.DecisionDeny},
			}})
		if !d.Allowed {
			msg := "The user did not allow a watch that runs this command."
			if d.Outcome == approvals.OutcomeExpired {
				msg = "Nobody answered the approval request in time, so the watch was not made."
			}
			if d.Answer != "" {
				msg += " Note from the user: " + d.Answer
			}
			return errors.New(msg)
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

func (p *Provider) routineTools(self domain.Bot) []tools.Tool {
	type listArgs struct {
		Bot string `json:"bot"`
	}
	type idArgs struct {
		ID string `json:"id"`
	}
	zone := usertz.Label(usertz.Location(context.Background(), p.Store))
	scheduleSchema := map[string]any{"type": "object",
		"description": "One of: {type: \"cron\", cron: \"0 8 * * 1-5\"}, {type: \"interval\", everySeconds: 3600}, {type: \"once\", at: \"2026-12-24T09:00\"}. Clock times are in the user's time zone (" + zone + ") unless you give another.",
		"properties": map[string]any{"type": enum("cron, interval or once", "cron", "interval", "once"),
			"cron":         str("5-field cron: minute hour day-of-month month day-of-week, in the time zone below"),
			"timezone":     str("IANA time zone for cron and for an \"at\" without offset. Leave it out for the user's time zone (" + zone + "); set it only when the user names another zone."),
			"everySeconds": num("Interval in seconds (min 60)"),
			"at":           str("Time for once: local time like 2026-12-24T09:00 (user's time zone), or RFC 3339 with an offset")},
		"required": []string{"type"}}
	watchSchema := map[string]any{"type": "object",
		"description": "What to watch. It is checked every everyMinutes (at least 5, default 10) without any model call; only a change starts a run, which gets what changed after the prompt. The first check only stores what it sees.",
		"properties": map[string]any{
			"kind":          enum("url: a web page or address; command: a shell command's output (in your sandbox and home folder; a non-zero exit is a failed check); file: a file or folder in your home folder; mcp: a tool of one of your connections", "url", "command", "file", "mcp"),
			"url":           str("For url: the address (http or https)."),
			"selector":      str("For url: optional CSS selector; only the text of the matching elements counts."),
			"contains":      str("Optional: only lines that contain this text count."),
			"command":       str("For command: the shell command. The user is always asked before such a watch is made."),
			"path":          str("For file: a path in your home folder, e.g. notes/todo.md or reports/"),
			"connection":    str("For mcp: the connection's name or id."),
			"tool":          str("For mcp: the tool name."),
			"arguments":     map[string]any{"type": "object", "description": "For mcp: the tool's arguments."},
			"everyMinutes":  num("How often to check, in minutes (min 5, default 10)."),
			"postNoChanges": boolean("Write \"no changes\" in the chat after a check that found none (default false)."),
		}, "required": []string{"kind"}}
	triggersSchema := map[string]any{"type": "array",
		"description": "What starts the routine (instead of schedule; you can combine several). Each is {type: \"schedule\", schedule: {...}}, {type: \"webhook\"} (an address other services POST to; the user finds its secret key in the app), {type: \"watch\", watch: {...}} or {type: \"event\", event: {...}} (something happens in an app; call event_sources first). In routine_update the list replaces all triggers: give the id of each trigger to keep (routine_list shows them), or its webhook gets a new address and key.",
		"items": map[string]any{"type": "object", "properties": map[string]any{
			"id":       str("Id of an existing trigger to keep (routine_update)."),
			"type":     enum("schedule, webhook, watch or event", "schedule", "webhook", "watch", "event"),
			"schedule": scheduleSchema,
			"watch":    watchSchema,
			"event":    eventSchema,
			"paused":   boolean("Pause this trigger."),
		}, "required": []string{"type"}}}
	notifyEnum := enum("When to notify the user about the result: on_findings (default: only when the run finds something to tell, as in \"tell me only if …\"), always (reminders, and results the user asked to hear every time; a 4-hourly routine then notifies 6 times a day) or never", "always", "on_findings", "never")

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
			Name: "routine_create", Kind: "acorn", Annotations: writes(),
			Description: "Make a routine: a prompt that runs for you later, regularly (schedule), when something happens in an app (event), when another service calls a webhook, or when something you watch changes. Write the prompt as an instruction to yourself. It does not run when it is made.",
			InputSchema: obj(withOptions(map[string]any{"name": str("Short name."), "prompt": str("What to do when it runs."),
				"schedule": scheduleSchema, "triggers": triggersSchema, "notify": notifyEnum, "bot": str("Other bot's @handle (needs manage bots permission).")}),
				"name", "prompt"),
			Handler: handler(func(ctx context.Context, call tools.Call, a routineCreateArgs) (tools.Result, error) {
				if p.Messenger != nil && p.Messenger.CurrentTrigger(p.sessionKey(ctx, call)) == "routine" {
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
			Name: "routine_list", Kind: "acorn", Annotations: readOnly(),
			Description: "List routines (yours by default).",
			InputSchema: obj(map[string]any{"bot": str("Other bot's @handle.")}),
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
				vs := make([]map[string]any, 0, len(rs))
				for _, r := range rs {
					vs = append(vs, routineView(r))
				}
				return jsonResult(vs), nil
			}),
		},
		p.gated(tools.Tool{
			Name: "routine_update", Kind: "acorn", Annotations: writes(),
			Description: "Change a routine: name, prompt, schedule (replaces the first schedule), triggers (replaces all triggers), enabled, notify, and the options beside, missed, endsAt, maxRuns, model (\"\" or 0 takes endsAt, model or maxRuns away).",
			InputSchema: obj(withOptions(map[string]any{"id": str("Routine id."), "name": str("New name."), "prompt": str("New prompt."),
				"schedule": scheduleSchema, "triggers": triggersSchema, "enabled": boolean("Turn on or off."), "notify": notifyEnum}), "id"),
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
					patch.Schedule = &sched
				}
				if a.Triggers != nil {
					if p.Messenger != nil && p.Messenger.CurrentTrigger(p.sessionKey(ctx, call)) == "routine" {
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
			Name: "routine_delete", Kind: "acorn", Annotations: destructive(),
			Description: "Delete a routine.",
			InputSchema: obj(map[string]any{"id": str("Routine id.")}, "id"),
			Handler: handler(func(ctx context.Context, call tools.Call, a idArgs) (tools.Result, error) {
				if _, err := changeable(ctx, call.BotID, a.ID); err != nil {
					return tools.Result{}, err
				}
				if err := p.Routines.Delete(ctx, a.ID); err != nil {
					return tools.Result{}, err
				}
				return tools.Text("Deleted."), nil
			}),
		}, argString("id")),
		{
			Name: "routine_run", Kind: "acorn", Annotations: writes(),
			Description: "Run a routine now (it is queued after your current turn).",
			InputSchema: obj(map[string]any{"id": str("Routine id.")}, "id"),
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

// --- user, secrets, files ---

func (p *Provider) userTools() []tools.Tool {
	type notifyArgs struct {
		Title string `json:"title"`
		Body  string `json:"body"`
	}
	return []tools.Tool{
		{
			Name: "notify_user", Kind: "acorn", Annotations: writes(),
			Description: "Send a notification to the user's devices. Use it when the user asked to be notified, and for results they should see when they are not watching the thread. Not needed for the result of a routine run: Acorn sends that itself.",
			InputSchema: obj(map[string]any{"title": str("Short title."), "body": str("The message.")}, "title", "body"),
			Handler: handler(func(ctx context.Context, call tools.Call, a notifyArgs) (tools.Result, error) {
				if strings.TrimSpace(a.Title) == "" {
					return tools.Result{}, errors.New("a notification needs a title")
				}
				if _, err := p.Notify.Notify(ctx, call.BotID, a.Title, a.Body, p.noteItem(ctx, call)); err != nil {
					return tools.Result{}, err
				}
				return tools.Text("Notification sent."), nil
			}),
		},
	}
}

func (p *Provider) miscTools() []tools.Tool {
	return []tools.Tool{
		{
			Name: "secrets_list", Kind: "acorn", Annotations: readOnly(),
			Description: "List the names of secrets you may use (never values). Use them as {{secret:NAME}} in connection tool arguments and computer_type, or with `acorn secret run`.",
			InputSchema: obj(map[string]any{}),
			Handler: handler(func(ctx context.Context, call tools.Call, _ struct{}) (tools.Result, error) {
				bot, err := p.Store.Bot(ctx, call.BotID)
				if err != nil {
					return tools.Result{}, err
				}
				all, err := p.Store.Secrets(ctx)
				if err != nil {
					return tools.Result{}, err
				}
				var vs []map[string]string
				for _, s := range all {
					if domain.SecretAllowed(s, bot) {
						vs = append(vs, map[string]string{"name": s.Name, "label": s.Label, "description": s.Description})
					}
				}
				if len(vs) == 0 {
					return tools.Text("You have no secrets. Use secret_request to ask the user for one."), nil
				}
				return jsonResult(vs), nil
			}),
		},
		{
			Name: "shared_files_path", Kind: "acorn", Annotations: readOnly(),
			Description: "Return the path of the folder shared by all bots (also linked as ~/shared).",
			InputSchema: obj(map[string]any{}),
			Handler: handler(func(ctx context.Context, call tools.Call, _ struct{}) (tools.Result, error) {
				return tools.Text(p.Files.SharedDir()), nil
			}),
		},
	}
}

type botCreateArgs struct {
	Name         string         `json:"name"`
	Role         string         `json:"role"`
	Instructions string         `json:"instructions"`
	Brain        *domain.Brain  `json:"brain"`
	Avatar       *domain.Avatar `json:"avatar"`
	// Optional narrowing; never wider than the creator's own rights.
	Permissions    *domain.BotPermissions `json:"permissions"`
	ApprovalPreset string                 `json:"approvalPreset"`
	ConnectionIDs  *[]string              `json:"connectionIds"`
	Secrets        *[]string              `json:"secrets"`
}
type routineCreateArgs struct {
	Name     string       `json:"name"`
	Prompt   string       `json:"prompt"`
	Schedule *scheduleArg `json:"schedule"`
	Triggers []triggerArg `json:"triggers"`
	Notify   string       `json:"notify"`
	Bot      string       `json:"bot"`
	optionArgs
}
