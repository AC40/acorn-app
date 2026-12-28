package app

import (
	"context"
	"time"

	"acorn/internal/domain"
)

const braveSecret = "BRAVE_API_KEY"

func (a *App) searchKey(ctx context.Context, botID string, use bool) string {
	secret, err := a.Store.Secret(ctx, braveSecret)
	if err != nil {
		return ""
	}
	bot, err := a.Store.Bot(ctx, botID)
	if err != nil || !domain.SecretAllowed(secret, bot) {
		return ""
	}
	var at time.Time
	if use {
		at = time.Now()
	}
	key, err := a.Store.SecretValue(ctx, secret.ID, at)
	if err != nil {
		return ""
	}
	return key
}
