package store

import (
	"context"
	"errors"
	"fmt"

	"acorn/internal/domain"
)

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
			continue
		}
		if err != nil {
			return nil, err
		}
		if v, err := s.open(sealed.sealed); err == nil {
			out[x.Name] = string(v)
		}
	}
	return out, nil
}
