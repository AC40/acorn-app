package acorntools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"acorn/internal/auth"
	"acorn/internal/bots"
	"acorn/internal/domain"
	"acorn/internal/tools"
)

type botCreateArgs struct {
	Name           string                 `json:"name"`
	Role           string                 `json:"role"`
	Instructions   string                 `json:"instructions"`
	Brain          *domain.Brain          `json:"brain"`
	Avatar         *domain.Avatar         `json:"avatar"`
	Permissions    *domain.BotPermissions `json:"permissions"`
	ApprovalPreset domain.Preset          `json:"approvalPreset"`
	ConnectionIDs  *[]string              `json:"connectionIds"`
	Secrets        *[]string              `json:"secrets"`
}

type botView struct {
	ID     string          `json:"id"`
	Handle string          `json:"handle"`
	Name   string          `json:"name"`
	Role   string          `json:"role"`
	Status domain.BotState `json:"status"`
	Brain  domain.Brain    `json:"brain"`
}

func (p *Provider) botTools(self domain.Bot) []tools.Tool {
	type msgArgs struct {
		To          string `json:"to"`
		Text        string `json:"text"`
		ExpectReply bool   `json:"expectReply"`
	}
	type replyArgs struct {
		ToItemID string `json:"toItemId"`
		To       string `json:"to"`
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
		"properties": map[string]any{"kind": tools.Enum("acp or api", "acp", "api"), "agentId": tools.Str("ACP agent id"),
			"provider": tools.Str("API provider id"), "model": tools.Str("Model id")}}

	out := []tools.Tool{{
		Name: "bots_list", Class: reads, Answer: tools.Clean,
		Description: "List the other bots on this server with their handles and roles.",
		InputSchema: tools.Schema(tools.Props{}),
		Handler: handler(func(ctx context.Context, call tools.Call, _ struct{}) (tools.Result, error) {
			bs, err := p.Bots.List(ctx)
			if err != nil {
				return tools.Result{}, err
			}
			var vs []botView
			for _, b := range bs {
				if b.ID != call.BotID {
					vs = append(vs, botView{ID: b.ID, Handle: "@" + b.Handle, Name: b.Name, Role: b.Role, Status: b.Status.State, Brain: b.Brain})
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
				Name: "bot_message", Class: works, Answer: tools.Clean,
				Description: "Send a message to another bot. That bot reads only what you send here, not your normal text. With expectReply: true they know that you would like an answer; it comes only if they write one with bot_message, as a new message in your thread. Do not wait for it. With answers, it is your answer to that message of theirs.",
				InputSchema: tools.Schema(tools.Props{"to": tools.Str("The bot's @handle or id."), "text": tools.Str("The message."),
					"expectReply": tools.Flag("Whether you would like an answer (default false). Only a hint: an answer is not guaranteed.")}, "to", "text"),
				Handler: handler(func(ctx context.Context, call tools.Call, a msgArgs) (tools.Result, error) {
					it, err := p.Engine.SendBotMessage(tools.WithCall(ctx, call), call.BotID, a.To, a.Text, a.ExpectReply)
					if err != nil {
						return tools.Result{}, err
					}
					msg := "Sent (item " + it.ID + ")."
					if a.ExpectReply {
						msg += " If they answer, it comes as a message in your thread."
					}
					return tools.Text(msg), nil
				}),
			},
			tools.Tool{
				Name: "bot_reply", Class: works, Answer: tools.Clean,
				Description: "Answer a message from another bot, by its item id. Only this reaches that bot: your normal text goes to the user.",
				InputSchema: tools.Schema(tools.Props{"toItemId": tools.Str("Item id of the bot message you answer."), "text": tools.Str("Your reply."), "to": tools.Str("The bot that wrote it (optional).")}, "toItemId", "text"),
				Handler: handler(func(ctx context.Context, call tools.Call, a replyArgs) (tools.Result, error) {
					if err := p.wroteTo(ctx, a.To, a.ToItemID); err != nil {
						return tools.Result{}, err
					}
					if _, err := p.Engine.BotReply(ctx, call.BotID, a.ToItemID, a.Text); err != nil {
						return tools.Result{}, err
					}
					return tools.Text("Reply sent."), nil
				}),
			})
		out = tools.Merge(out, tools.Tool{Name: "bot_message"}, tools.Props{"to": tools.Str("The bot's @handle or id."), "text": tools.Str("The message."),
			"answers": tools.Str("For a reply: the item id of the bot message you answer."), "toItemId": nil})
	}
	if self.Permissions.ManageBots {
		out = append(out, p.botChatTools()...)
		out = append(out,
			p.gated(tools.Tool{
				Name: "bot_create", Class: steers, Answer: tools.Clean,
				Description: "Create a new bot with its own thread, computer and memory.",
				InputSchema: tools.Schema(tools.Props{"name": tools.Str("Display name."), "role": tools.Str("Short role, e.g. \"Researcher\"."),
					"instructions": tools.Str("Standing instructions for the bot."), "brain": brainSchema,
					"avatar": map[string]any{"type": "object", "description": "Optional {shape, colors: [3 hex: middle, dark, light of one color], seed}. Shapes: " + strings.Join(domain.AvatarChoices, ", ") + "."},
					"permissions": map[string]any{"type": "object", "description": "Optional {manageBots, useComputer, shell, network, internet, sites, messageBots}. internet: \"sites\" lets the bot open only the websites in sites (domains; subdomains count), \"off\" none. The new bot never gets a right you do not have.",
						"properties": map[string]any{"internet": tools.Enum("", domain.InternetAll, domain.InternetSites, domain.InternetOff), "sites": map[string]any{"type": "array", "items": tools.Str("Domain")},
							"manageBots": tools.Flag(""), "useComputer": tools.Flag(""), "shell": tools.Flag(""), "network": tools.Flag(""), "messageBots": tools.Flag("")}},
					"approvalPreset": tools.Enum("Optional. Never looser than your own preset.", domain.PresetCareful, domain.PresetBalanced, domain.PresetAutonomous),
					"connectionIds":  map[string]any{"type": "array", "items": tools.Str("Connection id"), "description": "Optional connections to attach; only ones you may use."},
					"secrets":        map[string]any{"type": "array", "items": tools.Str("Secret name"), "description": "Optional secret names the bot may use; only ones you may use. Default: the secrets you may use."}},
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
				Name: "bot_update", Class: steers, Answer: tools.Clean,
				Description: "Change another bot's name, role, instructions or brain.",
				InputSchema: tools.Schema(tools.Props{"bot": tools.Str("@handle or id."), "name": tools.Str("New name."), "role": tools.Str("New role."),
					"instructions": tools.Str("New instructions (replaces the old ones)."), "brain": brainSchema}, "bot"),
				Handler: handler(func(ctx context.Context, call tools.Call, a updateArgs) (tools.Result, error) {
					b, err := p.Bots.Update(auth.WithBot(ctx, call.BotID), a.Bot, domain.BotInput{Name: a.Name, Role: a.Role, Instructions: a.Instructions, Brain: a.Brain})
					if err != nil {
						return tools.Result{}, err
					}
					return tools.Text("Updated @" + b.Handle + "."), nil
				}),
			}, argString("bot"), p.botChanges),
			p.gated(tools.Tool{
				Name: "bot_delete", Class: domain.ToolClass{Effect: domain.Deletes, Asks: domain.Always}, Answer: tools.Clean,
				Description: "Delete a bot. The user can bring it back for 30 days (Settings › Storage › Recently Deleted). The user is always asked first.",
				InputSchema: tools.Schema(tools.Props{"bot": tools.Str("@handle or id.")}, "bot"),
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
			}, argString("bot"), nil),
		)
	}
	return out
}

func (p *Provider) wroteTo(ctx context.Context, bot, itemID string) error {
	if strings.TrimSpace(bot) == "" {
		return nil
	}
	b, err := p.Bots.Get(ctx, bot)
	if err != nil {
		return err
	}
	var d domain.BotMessageData
	if it, err := p.Store.Item(ctx, itemID); err != nil || json.Unmarshal(it.Data, &d) != nil || d.FromBotID != b.ID {
		return fmt.Errorf("that message is not from @%s, so nothing was sent", b.Handle)
	}
	return nil
}

func presetStrictness(p domain.Preset) int {
	switch p {
	case domain.PresetCareful:
		return 2
	case domain.PresetAutonomous:
		return 0
	}
	return 1
}

func (p *Provider) limitChild(ctx context.Context, me domain.Bot, in *domain.BotInput,
	perms *domain.BotPermissions, preset domain.Preset, connIDs, secretNames *[]string) error {
	want := bots.DefaultPermissions()
	if perms != nil {
		want = *perms
	}
	mine := me.Permissions
	may := domain.BotPermissions{
		ManageBots:  want.ManageBots && mine.ManageBots,
		UseComputer: want.UseComputer && mine.UseComputer,
		Shell:       want.Shell && mine.Shell,
		Network:     want.Network, Internet: want.Internet, Sites: want.Sites,
		MessageBots: want.MessageBots && mine.MessageBots,
	}.Within(mine)
	in.Permissions = &may

	if preset == "" {
		preset = domain.PresetBalanced
	}
	if !preset.Valid() {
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
