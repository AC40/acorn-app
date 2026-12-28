package app

import (
	"context"
	"log/slog"

	"acorn/internal/approvals"
	"acorn/internal/secrets"
	"acorn/internal/store"
)

func scrubAll(st *store.Store, log *slog.Logger) func(context.Context, string) string {
	return func(ctx context.Context, text string) string {
		if text == "" {
			return ""
		}
		scrub, err := secrets.Scrubber(context.WithoutCancel(ctx), st)
		if err != nil {
			log.Error("app: a text goes to the safety check without its words", "err", err)
			return approvals.NotScrubbed
		}
		return scrub.String(text)
	}
}
