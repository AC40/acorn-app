package secrets

import (
	"context"
	"errors"
	"fmt"
	"time"

	"acorn/internal/store"
	"acorn/internal/vault"
)

func Scrubber(ctx context.Context, st *store.Store) (*vault.Scrubber, error) {
	all, err := st.Secrets(ctx)
	if err != nil {
		return nil, err
	}
	values := map[string]string{}
	for _, s := range all {
		v, err := st.SecretValue(ctx, s.ID, time.Time{})
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("read the secret %s: %w", s.Name, err)
		}
		values[s.Name] = v
	}
	return vault.NewScrubber(values), nil
}
