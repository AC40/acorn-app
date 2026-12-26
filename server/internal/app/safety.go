package app

import (
	"context"
	"log/slog"

	"acorn/internal/approvals"
	"acorn/internal/secrets"
	"acorn/internal/store"
)

// scrubAll removes the value of every secret from a text: the check and the
// list of decisions never hold one.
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
