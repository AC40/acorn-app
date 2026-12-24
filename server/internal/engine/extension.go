package engine

import "context"

// Extension is a feature outside the engine that gives a bot more tools.
type Extension interface {
	// SessionKey changes when the bot's tools of this feature change; the
	// session is then opened again, so that the brain sees them.
	SessionKey(ctx context.Context, botID string) string
	// Prompt is added to the tool guide in the system prompt: lines that
	// start with "- " and end with a line break, or "".
	Prompt(ctx context.Context, botID string) string
}
