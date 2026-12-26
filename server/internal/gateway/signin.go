package gateway

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"acorn/internal/domain"
)

// A connection whose OAuth sign-in expired asks the user to sign in again
// (Hooks.SignIn shows a card and waits), and the tool call goes on after.

// SignInRequest is a tool call that needs the user to sign in again.
type SignInRequest struct {
	domain.Session // the one that needs it
	ConnectionID   string
	ConnectionName string
	TurnID         string
	// NoWait: nobody waits for the sign-in (a routine's watch).
	NoWait bool
}

type noWaitKey struct{}

// WithoutWaiting marks calls that must not wait for a person to sign in.
func WithoutWaiting(ctx context.Context) context.Context {
	return context.WithValue(ctx, noWaitKey{}, true)
}

func noWait(ctx context.Context) bool { return ctx.Value(noWaitKey{}) != nil }

// expired reports whether err says that an OAuth sign-in is needed. A
// wrong API key is refused too, but signing in does not help there.
func (u *upstream) expired(err error) bool {
	var he *HumanError
	if !errors.As(err, &he) || he.State != "needs_auth" {
		return false
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.status.Auth == "oauth"
}

// ready returns a live session for a call. When the sign-in expired it asks
// the user to sign in again and goes on once they did.
func (s *Service) ready(ctx context.Context, in ApprovalInput, c domain.Connection) (*upstream, *session, error) {
	u, ses, err := s.open(ctx, in.BotID, c)
	if err == nil || !u.expired(err) {
		return u, ses, err
	}
	ok, reason := s.hooks.SignIn(ctx, SignInRequest{Session: in.Session, ConnectionID: c.ID, ConnectionName: c.Name, TurnID: in.TurnID, NoWait: noWait(ctx)})
	if ok {
		return s.open(ctx, in.BotID, c)
	}
	if reason != "" {
		err = &HumanError{State: "needs_auth", Message: reason, Err: err}
	}
	return u, nil, err
}

// knownTools is the last tool list of a connection whose sign-in expired.
func (s *Service) knownTools(ctx context.Context, u *upstream, err error) []*mcp.Tool {
	if !u.expired(err) {
		return nil
	}
	var list []*mcp.Tool
	if json.Unmarshal(s.hooks.LoadTools(ctx, u.conn.ID), &list) != nil {
		return nil
	}
	return list
}
