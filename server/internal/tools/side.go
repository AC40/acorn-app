package tools

import "context"

// SideHeader carries the id of a side chat on the MCP requests of its
// session, so that its tools act there and not in the bot's chat.
const SideHeader = "X-Acorn-Side"

// SideSession starts the second part of the engine's key of a side chat.
const SideSession = "side:"

// SideSessionOf is the engine's key of a side chat.
func SideSessionOf(botID, sideID string) string { return botID + "@" + SideSession + sideID }

// Session is the engine's key of the session that made the call, for the
// chat, a routine run beside it and a side chat.
func (c Call) Session() string {
	if c.SideID != "" {
		return SideSessionOf(c.BotID, c.SideID)
	}
	return SessionOf(c.BotID, c.RoutineID)
}

type sideCtxKey struct{}

// WithSide marks ctx as a call of a side chat ("" = no mark).
func WithSide(ctx context.Context, sideID string) context.Context {
	if sideID == "" {
		return ctx
	}
	return context.WithValue(ctx, sideCtxKey{}, sideID)
}

// SideOf returns the side chat that made the call ("" = none).
func SideOf(ctx context.Context) string {
	id, _ := ctx.Value(sideCtxKey{}).(string)
	return id
}
