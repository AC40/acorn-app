package channels

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"acorn/internal/domain"
	"acorn/internal/httpx"
	"acorn/internal/store"
)

// How a channel is made, changed, tried and removed.

// Input creates or (partly) changes a channel. Secret values are
// write-only: they go into the vault and are never shown again.
type Input struct {
	Kind     domain.ChannelKind `json:"kind"`
	Name     *string            `json:"name,omitempty"`
	BotID    *string            `json:"botId,omitempty"`
	Enabled  *bool              `json:"enabled,omitempty"`
	Telegram *TelegramInput     `json:"telegram,omitempty"`
	Email    *EmailInput        `json:"email,omitempty"`
	Slack    *SlackInput        `json:"slack,omitempty"`
}

// TestResult is the answer of POST /api/channels/{id}/test.
type TestResult struct {
	OK      bool    `json:"ok"`
	Message string  `json:"message"`
	Channel Channel `json:"channel"`
}

// Create adds a channel. It checks the credentials before saving.
func (s *Service) Create(ctx context.Context, in Input) (Channel, error) {
	now := domain.Now()
	r := record{ID: domain.NewID(), Kind: in.Kind, Enabled: true, CreatedAt: now, UpdatedAt: now}
	if in.Enabled != nil {
		r.Enabled = *in.Enabled
	}
	if trimmed(in.BotID) == "" {
		return Channel{}, httpx.Invalid("Choose the bot this channel delivers to.", "")
	}
	b, err := s.Store.Bot(ctx, *in.BotID)
	if err != nil {
		return Channel{}, httpx.Invalid("There is no bot "+*in.BotID+".", "")
	}
	r.BotID = b.ID
	if !r.begin(&in) {
		return Channel{}, httpx.Invalid("Unknown kind of channel. Use telegram, slack or email.", "")
	}
	draft := r.clone()
	set, err := draft.part().check(ctx, s, r.ID, in)
	if err != nil {
		return Channel{}, err
	}
	if r.OwnedSecrets, err = s.storeSecrets(ctx, nil, set.creds); err != nil {
		return Channel{}, err
	}
	set.apply(&r)
	if m := r.chat(); m != nil {
		*m.link() = newLinkCode()
	}
	r.Name = r.part().title()
	if name := trimmed(in.Name); name != "" {
		r.Name = name
	}
	if err := s.add(ctx, r); err != nil {
		s.dropSecrets(ctx, r.OwnedSecrets)
		return Channel{}, err
	}
	s.restart(r.ID)
	c, _ := s.View(r.ID)
	return c, nil
}

// begin gives a new record the part of its kind, and in what belongs to it. It
// reports whether there is such a kind.
func (r *record) begin(in *Input) bool {
	switch r.Kind {
	case domain.SourceTelegram:
		r.Telegram, in.Telegram = &tgConfig{ChatSwitches: ChatSwitches{SendNotifications: true}}, cmp.Or(in.Telegram, &TelegramInput{})
	case domain.SourceSlack:
		r.Slack, in.Slack = &slackConfig{ChatSwitches: ChatSwitches{SendNotifications: true}}, cmp.Or(in.Slack, &SlackInput{})
	case domain.SourceEmail:
		r.Email, in.Email = &emailConfig{}, cmp.Or(in.Email, &EmailInput{})
	default:
		return false
	}
	return true
}

// Patch changes a channel. Nothing is stored before every check has passed.
func (s *Service) Patch(ctx context.Context, id string, in Input) (Channel, error) {
	r, ok := s.get(id)
	if !ok {
		return Channel{}, errNotFound
	}
	if in.BotID != nil {
		b, err := s.Store.Bot(ctx, *in.BotID)
		if err != nil {
			return Channel{}, httpx.Invalid("There is no bot "+*in.BotID+".", "")
		}
		in.BotID = &b.ID
	}
	switch {
	case in.Telegram != nil && r.Kind != domain.SourceTelegram:
		return Channel{}, httpx.Invalid("This is not a Telegram channel.", "")
	case in.Email != nil && r.Kind != domain.SourceEmail:
		return Channel{}, httpx.Invalid("This is not an email channel.", "")
	case in.Slack != nil && r.Kind != domain.SourceSlack:
		return Channel{}, httpx.Invalid("This is not a Slack channel.", "")
	}
	set, err := r.part().check(ctx, s, id, in)
	if err != nil {
		return Channel{}, err
	}
	// The runner reads its setup when it starts. It rests during the change,
	// so that it does not store what it found out about the old one.
	s.stop(id)
	err = s.store(ctx, r, set, func(r *record) {
		if name := trimmed(in.Name); name != "" {
			r.Name = name
		}
		if in.Enabled != nil {
			r.Enabled = *in.Enabled
		}
		if in.BotID != nil {
			r.BotID = *in.BotID
		}
	})
	s.restart(id)
	if err != nil {
		return Channel{}, err
	}
	c, _ := s.View(id)
	return c, nil
}

// store puts a checked change into the vault and into the record as it is by
// then: chats and mail may have come in during the check.
func (s *Service) store(ctx context.Context, r record, set setup, edit func(r *record)) error {
	made, err := s.storeSecrets(ctx, r.OwnedSecrets, set.creds)
	if err != nil {
		return err
	}
	if _, err := s.update(ctx, r.ID, true, func(r *record) bool {
		edit(r)
		if set.apply != nil {
			set.apply(r)
		}
		r.OwnedSecrets = append(r.OwnedSecrets, made...)
		r.UpdatedAt = domain.Now()
		return true
	}); err != nil {
		s.dropSecrets(ctx, made)
		return err
	}
	if r.Email != nil && len(set.creds) > 0 {
		s.mailState(r.ID).token.forget() // it belongs to the old sign-in
	}
	return nil
}

// Delete removes a channel and the secrets it made.
func (s *Service) Delete(ctx context.Context, id string) error {
	r, ok := s.get(id)
	if !ok {
		return errNotFound
	}
	s.stop(id)
	if err := s.Store.DeleteSetting(ctx, settingPrefix+id); err != nil {
		return err
	}
	s.mu.Lock()
	delete(s.recs, id)
	delete(s.status, id)
	delete(s.runners, id)
	delete(s.mail, id)
	s.mu.Unlock()
	s.dropSecrets(ctx, r.OwnedSecrets)
	s.Bus.Publish(TypeChannelDeleted, map[string]string{"id": id})
	return nil
}

func (s *Service) dropSecrets(ctx context.Context, names []string) {
	for _, name := range names {
		if x, err := s.Store.Secret(ctx, name); err == nil {
			_ = s.Store.DeleteSecret(ctx, x.ID)
		}
	}
}

// NewLink makes a new one-time link code for a Telegram or Slack channel.
func (s *Service) NewLink(ctx context.Context, id string) (Channel, error) {
	r, ok := s.get(id)
	if !ok {
		return Channel{}, errNotFound
	}
	if r.chat() == nil {
		return Channel{}, httpx.Invalid("Only Telegram and Slack channels are linked.", "")
	}
	if _, err := s.update(ctx, id, true, func(r *record) bool {
		*r.chat().link() = newLinkCode()
		return true
	}); err != nil {
		return Channel{}, err
	}
	c, _ := s.View(id)
	return c, nil
}

// Unlink removes a linked chat of Telegram, or the linked user of Slack.
func (s *Service) Unlink(ctx context.Context, id, chatID string) (Channel, error) {
	r, ok := s.get(id)
	if !ok || r.chat() == nil {
		return Channel{}, errNotFound
	}
	var bad error
	if _, err := s.update(ctx, id, true, func(r *record) (changed bool) {
		changed, bad = r.chat().unlink(chatID)
		return changed
	}); cmp.Or(bad, err) != nil {
		return Channel{}, cmp.Or(bad, err)
	}
	s.restart(id)
	c, _ := s.View(id)
	return c, nil
}

// Test sends a test message (Telegram, Slack) or checks the mailbox now (email).
func (s *Service) Test(ctx context.Context, id string) (TestResult, error) {
	r, ok := s.get(id)
	if !ok {
		return TestResult{}, errNotFound
	}
	var res TestResult
	if s.botDeleted(ctx, r.BotID) {
		res.Message = botGone
	} else {
		res.OK, res.Message = r.part().test(ctx, s, r)
	}
	res.Channel, _ = s.View(id)
	return res, nil
}

// setup is a checked change of a channel. Nothing of it is stored yet: a
// change that Telegram, Slack or the mail server does not accept must leave the
// vault and the channel as they are.
type setup struct {
	creds []*credential
	// apply writes the change into a record, when creds have their names (nil:
	// nothing changes).
	apply func(r *record)
}

// credential is one secret of a channel.
type credential struct {
	current     string // the vault secret that the channel uses now
	name        string // the one it will use; "" for a pasted value until it is stored
	value       string // "" when the user gave nothing new
	base, label string // for a pasted value
}

// --- secrets ---

func trimmed(v *string) string { return strings.TrimSpace(domain.Deref(v)) }

// pick takes a pasted value or the name of a vault secret into c; without
// both c stays with the current secret.
func (s *Service) pick(ctx context.Context, c *credential, pasted, named *string) error {
	c.name = c.current
	if v := trimmed(pasted); v != "" {
		c.name, c.value = "", v
		return nil
	}
	name := trimmed(named)
	if name == "" {
		return nil
	}
	x, err := s.Store.Secret(ctx, name)
	if err != nil {
		return httpx.Invalid(fmt.Sprintf("There is no secret named %s in the vault.", name), "Check the name under Settings › Secrets, or paste the value instead.")
	}
	c.name = x.Name
	c.value, err = s.secretValue(ctx, x.Name)
	if err == nil && c.value == "" {
		return httpx.Invalid("The secret "+x.Name+" is empty.", "")
	}
	return err
}

// valueOf is the new value of c, or else the stored one.
func (s *Service) valueOf(ctx context.Context, c *credential) (string, error) {
	if c.value != "" {
		return c.value, nil
	}
	v, err := s.secretValue(ctx, c.name)
	if err != nil {
		return "", httpx.Invalid(err.Error(), "")
	}
	return v, nil
}

// secretValue reads a vault secret without counting a bot use.
func (s *Service) secretValue(ctx context.Context, name string) (string, error) {
	v, err := s.Store.SecretValue(ctx, name, time.Time{})
	if errors.Is(err, store.ErrNotFound) {
		return "", fmt.Errorf("the secret %s is not in the vault", name)
	}
	return strings.TrimSpace(v), err
}

// storeSecrets puts pasted values into the vault: over a secret that the
// channel owns, or as new ones. It returns the names of the new ones.
func (s *Service) storeSecrets(ctx context.Context, owned []string, creds []*credential) (made []string, err error) {
	for _, c := range creds {
		if c.name != "" {
			continue
		}
		if slices.Contains(owned, c.current) {
			if x, err := s.Store.Secret(ctx, c.current); err == nil {
				x.UpdatedAt = domain.Now()
				if err := s.Store.UpdateSecret(ctx, x, &c.value); err != nil {
					s.dropSecrets(ctx, made)
					return nil, err
				}
				c.name = c.current
				continue
			}
		}
		if c.name, err = s.storeSecret(ctx, c.base, c.label, c.value); err != nil {
			s.dropSecrets(ctx, made)
			return nil, err
		}
		made = append(made, c.name)
	}
	return made, nil
}

// storeSecret puts a pasted value into the vault under a free name based on
// base. No bot may use it (botIds []). It returns the name.
func (s *Service) storeSecret(ctx context.Context, base, label, value string) (string, error) {
	now := domain.Now()
	for i := 1; i < 100; i++ {
		name := base
		if i > 1 {
			name = fmt.Sprintf("%s_%d", base, i)
		}
		x := domain.Secret{ID: domain.NewID(), Name: name, Label: label,
			Description: "Used by an Acorn channel. No bot can read it.", BotIDs: []string{}, CreatedAt: now, UpdatedAt: now}
		err := s.Store.CreateSecret(ctx, x, value)
		if errors.Is(err, store.ErrConflict) {
			continue
		}
		if err != nil {
			return "", err
		}
		return name, nil
	}
	return "", errors.New("no free secret name")
}
