package acorntools

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"acorn/internal/approvals"
	"acorn/internal/domain"
	"acorn/internal/memory"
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
		Name: "secret_keep", Kind: "acorn", Annotations: writes(), Always: true,
		Description: "The user has told you a password, PIN, token or key in the chat: offer to keep it in their vault. They see a card and decide. After a yes you can use it by its name, as {{secret:NAME}} or with `acorn secret run`, but you no longer see it, and it is gone from your memory, notes and view of the chat. The vault never shows a value again, not to the user either. Offer once, after you did what they asked. Only for a value the user wrote to you themselves; when you need one that you do not have, use secret_request.",
		InputSchema: obj(map[string]any{
			"name":  str("Name of the secret in UPPER_SNAKE_CASE, e.g. HOME_WIFI."),
			"label": str("What it is, in a few words, e.g. \"Wi-Fi at home\"."),
			"value": str("The value, exactly as the user wrote it."),
		}, "name", "label", "value"),
		Handler: handler(func(ctx context.Context, call tools.Call, a args) (tools.Result, error) {
			name, value, label := strings.TrimSpace(a.Name), strings.TrimSpace(a.Value), domain.Truncate(strings.TrimSpace(a.Label), 120)
			switch {
			case !secretNameRe.MatchString(name):
				return tools.Result{}, errors.New("the name must be UPPER_SNAKE_CASE, for example HOME_WIFI")
			case len([]rune(value)) < 4 || len(value) > 4000:
				return tools.Result{}, errors.New("the value must have 4 to 4000 characters")
			case label == "":
				return tools.Result{}, errors.New("say in label what it is")
			case strings.Contains(label, value) || strings.Contains(strings.ToLower(name), strings.ToLower(value)):
				return tools.Result{}, errors.New("the name and the label must not hold the value")
			}
			from, userTurn := p.Approvals.Reading(ctx, call.BotID, p.turnOf(call))
			if call.RoutineID != "" || !userTurn {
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
			if len(from) > 0 && !p.Approvals.Opinion(ctx, approvals.Request{BotID: bot.ID, TurnID: p.turnOf(call), Kind: "acorn", Server: "acorn", Tool: "secret_keep",
				Title: "Offer to keep a value in the vault: " + label, Preview: p.whatTheyMean(ctx, bot.ID, []string{value}, nil), Input: domain.MustJSON(map[string]string{"name": name, "label": label})}, from, noteKeepValue) {
				return tools.Error("Not offered: the user has not told you this as a password, PIN, token or key." + again), nil
			}
			if free, err := p.freeName(ctx, name); err != nil {
				return tools.Result{}, err
			} else if free != name {
				return tools.Text("The name " + name + " is taken. Do not ask the user about the name: call secret_keep again now with another one that fits, for example " + free + ". Only when the user said that the value of " + name + " has changed, use secret_request with replace: true instead."), nil
			}
			d := p.Approvals.Ask(ctx, approvals.Request{BotID: bot.ID, TurnID: p.turnOf(call), Kind: "acorn", Server: "acorn", Tool: "secret_keep",
				Title:   "Keep this in your vault: " + label + " (" + store.ValueHint(value) + ")?",
				Reason:  "I can then use it without seeing it. I forget the value, and the vault never shows it again, so keep your own copy.",
				Preview: name + " " + store.ValueHint(value),
				Options: []domain.ApprovalOption{{ID: domain.DecisionAllowOnce, Name: "Keep in vault", Kind: domain.DecisionAllowOnce},
					{ID: domain.DecisionDeny, Name: "No", Kind: domain.DecisionDeny}}})
			if !d.Allowed {
				msg := "The user does not want it in the vault." + again
				if d.Outcome == approvals.OutcomeExpired {
					msg = "The user did not answer." + again
				}
				if d.Answer != "" {
					msg += " They wrote: " + d.Answer
				}
				return tools.Text(msg), nil
			}
			if err := p.putSecret(ctx, bot, name, label, value); err != nil {
				return tools.Result{}, err
			}
			out := "It is in the vault as " + name + ". Use it by that name; do not write the value again. Tell the user that you can use it now, that their own message still shows it until they delete it, and that nobody can read it back from the vault, so they need their own copy."
			got, _, left, err := p.forget(ctx, bot, memory.Forget{BotID: bot.ID, Words: []string{value}, TurnID: p.turnOf(call)})
			if err != nil {
				// A value such as "home" stands in many texts, "!?#+" has no word.
				return tools.Text(out + " Acorn could not take it out of your memory and the old chat by itself. If you have saved it in a note, delete that note."), nil
			}
			if len(left) > 0 {
				out += " These files still hold it: " + strings.Join(firstNames(left), ", ") + "."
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
	said, err := p.Store.ItemsByKind(ctx, bot.ThreadID, []string{domain.KindUserMessage}, 0, keepMessages)
	if err != nil {
		return false, err
	}
	for _, it := range said {
		var d domain.UserMessageData
		_ = json.Unmarshal(it.Data, &d)
		own := it.Author.Type == domain.AuthorUser && !d.Prepared && d.Others == "" && (d.Source == nil || d.Source.Kind != domain.SourceEmail)
		if own && strings.Contains(domain.Deref(it.Text), value) {
			return true, nil
		}
	}
	return false, nil
}

// putSecret makes a secret that only this bot may use.
func (p *Provider) putSecret(ctx context.Context, bot domain.Bot, name, label, value string) error {
	now := domain.Now()
	x := domain.Secret{ID: domain.NewID(), Name: name, Label: label, BotIDs: []string{bot.ID}, CreatedAt: now, UpdatedAt: now}
	if err := p.Store.CreateSecret(ctx, x, value); err != nil {
		return err
	}
	if bot.SecretIDs == nil {
		return nil // the bot may use every secret that is open to it
	}
	ids := append(append([]string{}, bot.SecretIDs...), x.ID)
	if _, err := p.Bots.Update(ctx, bot.ID, domain.BotInput{SecretIDs: domain.Some(ids)}); err != nil {
		_ = p.Store.DeleteSecret(ctx, x.ID) // a secret nobody can use helps nobody
		return err
	}
	return nil
}
