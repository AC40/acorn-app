package tools

import (
	"context"
	"strconv"
	"strings"
)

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

// FrontPrefix starts the id of a front session: a second session of the
// chat that answers the user while the first one works. It uses the plumbing
// of side chats, but writes into the chat itself.
const FrontPrefix = "front-"

// FrontID names the front session n (1, 2, …).
func FrontID(n int) string { return FrontPrefix + strconv.Itoa(n) }

// IsFront says whether a side id is that of a front session.
func IsFront(sideID string) bool { return strings.HasPrefix(sideID, FrontPrefix) }
