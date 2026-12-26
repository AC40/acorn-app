package store

import (
	"context"
	"errors"
	"fmt"

	"acorn/internal/domain"
)

// SecretForBot opens a secret for a bot that may use it, and counts the use.
// The errors are texts for the bot.
func (s *Store) SecretForBot(ctx context.Context, bot domain.Bot, name string) (string, error) {
	x, err := s.Secret(ctx, name)
	if errors.Is(err, ErrNotFound) {
		return "", fmt.Errorf("there is no secret named %s (secrets_list shows the names)", name)
	}
	if err != nil {
		return "", err
	}
	if !domain.SecretAllowed(x, bot) {
		return "", fmt.Errorf("you are not allowed to use the secret %s", name)
	}
	v, err := s.SecretValue(ctx, x.ID, domain.Now())
	if err != nil {
		return "", fmt.Errorf("the secret %s could not be opened", name)
	}
	return v, nil
}

// SecretsOfBot returns the values of all secrets a bot may use, by name, to
// take them out of texts. That is no use of them. When they cannot be read,
// the caller gets the error and must show nothing.
func (s *Store) SecretsOfBot(ctx context.Context, bot domain.Bot) (map[string]string, error) {
	all, err := s.Secrets(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, x := range all {
		if !domain.SecretAllowed(x, bot) {
			continue
		}
		sealed, err := s.SealedSecret(ctx, x.ID)
		if errors.Is(err, ErrNotFound) {
			continue // deleted since the list was read
		}
		if err != nil {
			return nil, err
		}
		// A value that the key does not open can be used by nobody. It must
		// not keep the others from being taken out.
		if v, err := s.open(sealed.sealed); err == nil {
			out[x.Name] = string(v)
		}
	}
	return out, nil
}
