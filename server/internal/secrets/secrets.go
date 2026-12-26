// Package secrets owns the rules of the vault: how a secret is named, who may
// use it, and how a bot's command gets its value.
package secrets

import (
	"context"
	"errors"
	"regexp"
	"strings"

	"acorn/internal/approvals"
	"acorn/internal/domain"
	"acorn/internal/store"
)

// Bots tells the apps about bots whose lists changed (bots.Service).
type Bots interface {
	ChangeAccess(ctx context.Context, change func() error) error
}

// Service works on the vault. It keeps no state of its own.
type Service struct {
	Store     *store.Store
	Bots      Bots
	Approvals *approvals.Service
}

// Error is a refusal with words for the user or the bot.
type Error struct {
	Code    string // conflict | unknown_secret | secret_not_allowed | denied
	Message string
	Hint    string
}

func (e *Error) Error() string { return e.Message }

func taken(name, hint string) error {
	return &Error{"conflict", "A secret named " + name + " already exists.", hint}
}

var nameRe = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,63}$`)

// ValidName reports whether a secret may have this name.
func ValidName(name string) bool { return nameRe.MatchString(name) }

// Create puts a new secret into the vault.
func (s Service) Create(ctx context.Context, in domain.SecretInput) (domain.Secret, error) {
	return s.create(ctx, in)
}

// create puts the secret on the lists of the bots in also, too.
func (s Service) create(ctx context.Context, in domain.SecretInput, also ...string) (domain.Secret, error) {
	if domain.Deref(in.Value) == "" {
		return domain.Secret{}, domain.Invalid("the secret needs a value")
	}
	now := domain.Now()
	x := domain.Secret{ID: domain.NewID(), CreatedAt: now, UpdatedAt: now}
	if err := s.apply(ctx, &x, in); err != nil {
		return x, err
	}
	err := s.Bots.ChangeAccess(ctx, func() error { return s.Store.CreateSecret(ctx, x, *in.Value, also...) })
	if errors.Is(err, store.ErrConflict) {
		return x, taken(x.Name, "Edit that secret, or choose another name.")
	}
	if err != nil {
		return x, err
	}
	return s.Store.Secret(ctx, x.ID)
}

// Update changes what in names. An empty value leaves the value as it is.
func (s Service) Update(ctx context.Context, id string, in domain.SecretInput) (domain.Secret, error) {
	x, err := s.Store.Secret(ctx, id)
	if err != nil {
		return x, err
	}
	if err := s.apply(ctx, &x, in); err != nil {
		return x, err
	}
	if domain.Deref(in.Value) == "" {
		in.Value = nil
	}
	x.UpdatedAt = domain.Now()
	err = s.Bots.ChangeAccess(ctx, func() error { return s.Store.UpdateSecret(ctx, x, in.Value) })
	if errors.Is(err, store.ErrConflict) {
		return x, taken(x.Name, "Choose another name.")
	}
	if err != nil {
		return x, err
	}
	return s.Store.Secret(ctx, x.ID)
}

func (s Service) apply(ctx context.Context, x *domain.Secret, in domain.SecretInput) error {
	if in.Name != nil {
		x.Name = strings.TrimSpace(*in.Name)
	}
	if !ValidName(x.Name) {
		return domain.Invalid("a secret name uses UPPER_SNAKE_CASE, for example GITHUB_TOKEN")
	}
	if in.Label != nil {
		x.Label = strings.TrimSpace(*in.Label)
	}
	if x.Label == "" {
		x.Label = x.Name
	}
	if in.Description != nil {
		x.Description = *in.Description
	}
	if !in.BotIDs.Set {
		return nil
	}
	if in.BotIDs.Null {
		x.BotIDs = nil
		return nil
	}
	x.BotIDs = []string{}
	for _, ref := range in.BotIDs.Value {
		b, err := s.Store.Bot(ctx, ref)
		if errors.Is(err, store.ErrNotFound) {
			return domain.Invalid("unknown bot " + ref)
		}
		if err != nil {
			return err
		}
		x.BotIDs = append(x.BotIDs, b.ID)
	}
	return nil
}

// Answer ends the request of a bot for a secret: the value goes straight into
// the vault. It is never part of the request, its card, an event or a log.
// With allBots every bot may use a new secret, else only the one that asked.
func (s Service) Answer(ctx context.Context, requestID, value string, allBots bool, by string) (domain.ApprovalRequest, error) {
	// A copied value often ends with a line break, which no field shows.
	value = strings.Trim(value, "\r\n")
	if strings.TrimSpace(value) == "" {
		return domain.ApprovalRequest{}, domain.Invalid("the secret needs a value")
	}
	return s.Approvals.SaveSecret(ctx, requestID, by, func(ar domain.ApprovalRequest) error {
		ask := ar.SecretRequest
		bot, err := s.Store.Bot(ctx, ar.BotID)
		if err != nil {
			return err
		}
		old, err := s.Store.Secret(ctx, ask.Name)
		if err == nil {
			if !ask.Replaces || !domain.SecretAllowed(old, bot) {
				// It was made or closed to this bot after the bot asked. The card
				// did not say that a value gets replaced, so it is not.
				return taken(ask.Name, "Change it, or let "+bot.Name+" use it, in Settings › Secrets. Then answer this card with “Not now”.")
			}
			old.UpdatedAt = domain.Now()
			return s.Store.UpdateSecret(ctx, old, &value)
		}
		if !errors.Is(err, store.ErrNotFound) {
			return err
		}
		in := domain.SecretInput{Name: &ask.Name, Label: &ask.Label, Description: &ar.Reason, Value: &value}
		if !allBots {
			in.BotIDs = domain.Some([]string{bot.ID})
		}
		_, err = s.create(ctx, in, bot.ID)
		return err
	})
}

// For lists the secrets a bot may use.
func (s Service) For(ctx context.Context, bot domain.Bot) ([]domain.Secret, error) {
	all, err := s.Store.Secrets(ctx)
	out := []domain.Secret{}
	for _, x := range all {
		if domain.SecretAllowed(x, bot) {
			out = append(out, x)
		}
	}
	return out, err
}

// Use is a command of a bot that wants the values of secrets.
type Use struct {
	domain.Session // the one the command runs in
	TurnID         string
	ThreadID       string // "" = the thread of the turn
	Names          []string
	Command        string
}

// Resolve gives the values by name, after the user or a rule allowed it.
func (s Service) Resolve(ctx context.Context, u Use) (map[string]string, error) {
	if len(u.Names) == 0 {
		return nil, domain.Invalid("names is empty")
	}
	bot, err := s.Store.Bot(ctx, u.BotID)
	if err != nil {
		return nil, err
	}
	for _, n := range u.Names {
		x, err := s.Store.Secret(ctx, n)
		if errors.Is(err, store.ErrNotFound) {
			return nil, unknown(n)
		}
		if err != nil {
			return nil, err
		}
		if !domain.SecretAllowed(x, bot) {
			return nil, &Error{"secret_not_allowed", "This bot may not use the secret " + n + ".", "The user can allow it in the bot's settings › Secrets."}
		}
	}
	title := "Use secrets " + strings.Join(u.Names, ", ")
	if u.Command != "" {
		title += " for: " + domain.Truncate(u.Command, 80)
	}
	d := s.Approvals.Check(ctx, approvals.Request{BotID: bot.ID, TurnID: u.TurnID, ThreadID: u.ThreadID, Session: u.Session,
		Kind: approvals.KindSecret, Server: "acorn", Tool: "secret_run", Title: title, Preview: u.Command,
		Input: domain.MustJSON(map[string]any{"names": u.Names, "command": u.Command})})
	if !d.Allowed {
		return nil, denied(d)
	}
	values := map[string]string{}
	for _, n := range u.Names {
		v, err := s.Store.SecretValue(ctx, n, domain.Now())
		if errors.Is(err, store.ErrNotFound) {
			return nil, unknown(n)
		}
		if err != nil {
			return nil, err
		}
		values[n] = v
	}
	return values, nil
}

func unknown(name string) error {
	return &Error{"unknown_secret", "There is no secret named " + name + ".", "Run \"acorn secret list\" to see the names you may use."}
}

func denied(d approvals.Decision) error {
	if t := d.DenialText(); t != "" {
		return &Error{"denied", t, ""}
	}
	e := &Error{"denied", "The user did not allow using these secrets.", "Ask the user, or ask them to add an approval rule."}
	if d.Outcome == approvals.OutcomeExpired {
		e.Message = "Nobody answered the approval request in time."
	}
	if d.Answer != "" {
		e.Hint = "Note from the user: " + d.Answer
	}
	return e
}
