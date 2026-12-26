package app

import (
	"context"
	"time"

	"acorn/internal/domain"
)

// braveSecret is the name that the catalog gives the key of Brave Search.
const braveSecret = "BRAVE_API_KEY"

// searchKey is the key for Brave Search in the vault, for a bot that may use
// it.
func (a *App) searchKey(ctx context.Context, botID string, use bool) string {
	secret, err := a.Store.Secret(ctx, braveSecret)
	if err != nil {
		return ""
	}
	bot, err := a.Store.Bot(ctx, botID)
	if err != nil || !domain.SecretAllowed(secret, bot) {
		return ""
	}
	var at time.Time // zero does not count as a use
	if use {
		at = time.Now()
	}
	key, err := a.Store.SecretValue(ctx, secret.ID, at)
	if err != nil {
		return ""
	}
	return key
}
