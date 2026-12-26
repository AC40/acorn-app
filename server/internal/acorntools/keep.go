package acorntools

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"acorn/internal/approvals"
	"acorn/internal/domain"
	"acorn/internal/memory"
	"acorn/internal/secrets"
	"acorn/internal/store"
	"acorn/internal/tools"
)

// secret_keep: the user has told the bot a password in the chat, and the bot
// offers to put it into the vault. After a yes the bot no longer sees it.

const noteKeepValue = "This only shows the user a card that offers to keep a value in their vault; a yes also takes the words out of the bot's memory and notes. Allow it when the user themselves told the bot this value above as a password, PIN, token or key, and the label says what it is. Deny it when the words are ordinary ones or something else than the label says."

// keepMessages is how far back in the chat the value may stand.
const keepMessages = 50

func (p *Provider) secretKeepTool() tools.Tool {
	type args struct {
		Name  string `json:"name"`
		Label string `json:"label"`
		Value string `json:"value"`
	}
	const again = " Do not offer it again for this value, and do not save the value to memory."
	return tools.Tool{
		Name: "secret_keep", Class: works, Answer: tools.Clean, Always: true,
		Description: "The user has told you a password, PIN, token or key in the chat: offer to keep it in their vault. They see a card and decide. After a yes you can use it by its name, as {{secret:NAME}} or with `acorn secret run`, but you no longer see it, and it is gone from your memory, notes and view of the chat. The vault never shows a value again, not to the user either. Offer once, after you did what they asked. Only for a value the user wrote to you themselves; when you need one that you do not have, use secret_request.",
		InputSchema: tools.Schema(tools.Props{
			"name":  tools.Str("Name of the secret in UPPER_SNAKE_CASE, e.g. HOME_WIFI."),
			"label": tools.Str("What it is, in a few words, e.g. \"Wi-Fi at home\"."),
			"value": tools.Str("The value, exactly as the user wrote it."),
		}, "name", "label", "value"),
		Handler: handler(func(ctx context.Context, call tools.Call, a args) (tools.Result, error) {
			name, value, label := strings.TrimSpace(a.Name), strings.TrimSpace(a.Value), domain.Truncate(strings.TrimSpace(a.Label), 120)
			switch {
			case !secrets.ValidName(name):
				return tools.Result{}, errors.New("the name must be UPPER_SNAKE_CASE, for example HOME_WIFI")
			case len([]rune(value)) < 4 || len(value) > 4000:
				return tools.Result{}, errors.New("the value must have 4 to 4000 characters")
			case label == "":
				return tools.Result{}, errors.New("say in label what it is")
			case strings.Contains(label, value) || strings.Contains(strings.ToLower(name), strings.ToLower(value)):
				return tools.Result{}, errors.New("the name and the label must not hold the value")
			}
			turn := p.Engine.TurnOf(ctx, call)
			from, userTurn := p.Approvals.Reading(ctx, call.BotID, turn)
			if call.RoutineID() != "" || !userTurn {
				return tools.Error("Offer this only in the chat, when the user has just told you the value."), nil
			}
			bot, err := p.Store.Bot(ctx, call.BotID)
			if err != nil {
				return tools.Result{}, err
			}
			if ok, err := p.userTold(ctx, bot, value); err != nil {
				return tools.Result{}, err
			} else if !ok {
				return tools.Error("The user has not written this value to you, so it is not yours to keep. Use secret_request when you need a secret."), nil
			}
			// A yes to the card also takes the words out of memory and notes. A
			// mail could name ordinary words of the user and call them a password.
			if len(from) > 0 {
				req := approvals.RequestFor(call, turn)
				req.Title, req.Preview = "Offer to keep a value in the vault: "+label, p.whatTheyMean(ctx, bot.ID, []string{value}, nil)
				req.Input = domain.MustJSON(map[string]string{"name": name, "label": label})
				if !p.Approvals.Opinion(ctx, req, from, noteKeepValue) {
					return tools.Error("Not offered: the user has not told you this as a password, PIN, token or key." + again), nil
				}
			}
			if free, err := p.freeName(ctx, name); err != nil {
				return tools.Result{}, err
			} else if free != name {
				return tools.Text("The name " + name + " is taken. Do not ask the user about the name: call secret_keep again now with another one that fits, for example " + free + ". Only when the user said that the value of " + name + " has changed, use secret_request with replace: true instead."), nil
			}
			card := approvals.RequestFor(call, turn)
			card.Input = nil // it has the value
			card.Title = "Keep this in your vault: " + label + " (" + store.ValueHint(value) + ")?"
			card.Reason = "I can then use it without seeing it. I forget the value, and the vault never shows it again, so keep your own copy."
			card.Preview = name + " " + store.ValueHint(value)
			card.Options = []domain.ApprovalOption{{ID: domain.DecisionAllowOnce, Name: "Keep in vault", Kind: domain.DecisionAllowOnce},
				{ID: domain.DecisionDeny, Name: "No", Kind: domain.DecisionDeny}}
			d := p.Approvals.Ask(ctx, card)
			if !d.Allowed {
				return tools.Text(denied(d, "The user does not want it in the vault."+again, "The user did not answer."+again)), nil
			}
			vault := secrets.Service{Store: p.Store, Bots: p.Bots}
			if _, err := vault.Create(ctx, domain.SecretInput{Name: &name, Label: &label, Value: &value, BotIDs: domain.Some([]string{bot.ID})}); err != nil {
				return tools.Result{}, err
			}
			out := "It is in the vault as " + name + ". Use it by that name; do not write the value again. Tell the user that you can use it now, that their own message still shows it until they delete it, and that nobody can read it back from the vault, so they need their own copy."
			got, scrubbed, err := p.forget(ctx, bot, memory.Forget{BotID: bot.ID, Words: []string{value}, TurnID: turn})
			if err != nil {
				// A value such as "home" stands in many texts, "!?#+" has no word.
				return tools.Text(out + " Acorn could not take it out of your memory and the old chat by itself. If you have saved it in a note, delete that note."), nil
			}
			if len(scrubbed.Left) > 0 {
				out += " These files still hold it: " + strings.Join(firstNames(scrubbed.Left), ", ") + "."
			}
			if n := scrubbed.NotChecked; n > 0 {
				out += fmt.Sprintf(" %d files are very large or cannot be read, they were not checked.", n)
			}
			if len(got.Others) > 0 {
				out += " Other bots remember it too: @" + strings.Join(got.Others, ", @") + "."
			}
			return tools.Text(out), nil
		}),
	}
}

// freeName is the name itself, or the next free one: HOME_WIFI_2.
func (p *Provider) freeName(ctx context.Context, name string) (string, error) {
	for n, try := 2, name; ; n++ {
		if _, err := p.Store.Secret(ctx, try); errors.Is(err, store.ErrNotFound) {
			return try, nil
		} else if err != nil {
			return "", err
		}
		try = name + "_" + strconv.Itoa(n)
	}
}

// userTold says whether the user wrote a value in the bot's chat. A mail that
// came in there is not their own word.
func (p *Provider) userTold(ctx context.Context, bot domain.Bot, value string) (bool, error) {
	said, err := p.Store.ItemsByKind(ctx, bot.ThreadID, []domain.ItemKind{domain.KindUserMessage}, 0, keepMessages)
	if err != nil {
		return false, err
	}
	for _, it := range said {
		if memory.UserWrote(it) && strings.Contains(domain.Deref(it.Text), value) {
			return true, nil
		}
	}
	return false, nil
}
