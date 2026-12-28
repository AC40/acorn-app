package engine

import "context"

type Extension interface {
	SessionKey(ctx context.Context, botID string) string
	Prompt(ctx context.Context, botID string) string
}
