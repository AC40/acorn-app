package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// A connection whose OAuth sign-in expired asks the user to sign in again
// (Hooks.SignIn shows a card and waits), and the tool call goes on after.

// SignInRequest is a tool call that needs the user to sign in again.
type SignInRequest struct {
	BotID          string
	ConnectionID   string
	ConnectionName string
	TurnID         string
	GroupID        string
	TaskID         string // the background task that needs it
	// NoWait: nobody waits for the sign-in (a routine's watch).
	NoWait bool
}

type noWaitKey struct{}

// WithoutWaiting marks calls that must not wait for a person to sign in.
func WithoutWaiting(ctx context.Context) context.Context {
	return context.WithValue(ctx, noWaitKey{}, true)
}

// expired reports whether err says that an OAuth sign-in is needed. A
// wrong API key also answers 401, but signing in does not help there.
func (u *upstream) expired(err error) bool {
	var he *HumanError
	if !errors.As(err, &he) || he.State != "needs_auth" {
		return false
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.authKind() == "oauth"
}

// unauthorized reports whether a call failed because the server did not
// take the token any more.
func (u *upstream) unauthorized(err error) bool {
	if err == nil || u.authKindNow() != "oauth" {
		return false
	}
	u.mu.Lock()
	obs := u.lastHTTP
	u.mu.Unlock()
	if obs == nil {
		return false
	}
	code, _ := obs.get()
	msg := strings.ToLower(err.Error())
	return code == http.StatusUnauthorized && (strings.Contains(msg, "unauthorized") || strings.Contains(msg, "401"))
}

func (u *upstream) authKindNow() string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.authKind()
}

// ready returns a live session. When the sign-in expired it asks the user
// to sign in again and goes on once they did.
func (s *Service) ready(ctx context.Context, botID string, c Connection, turnID string) (*upstream, *mcp.ClientSession, error) {
	u := s.upstream(c)
	cs, err := u.ensure(ctx, false)
	if err == nil || s.hooks.SignIn == nil || !u.expired(err) {
		return u, cs, err
	}
	noWait, _ := ctx.Value(noWaitKey{}).(bool)
	ok, reason := s.hooks.SignIn(ctx, SignInRequest{BotID: botID, ConnectionID: c.ID, ConnectionName: c.Name, TurnID: turnID,
		GroupID: groupOf(ctx), TaskID: taskOf(ctx), NoWait: noWait})
	if !ok {
		if reason != "" {
			err = &HumanError{State: "needs_auth", Message: reason, Err: err}
		}
		return u, nil, err
	}
	u = s.upstream(c) // a test after the sign-in may have made a new one
	cs, err = u.ensure(ctx, true)
	return u, cs, err
}

// --- the tool list of a connection that cannot be reached now ---

// saveTools keeps the tool list, so that a session that opens while the
// sign-in is expired still offers the tools (a call then asks for the
// sign-in). Callers hold u.mu.
func (u *upstream) saveTools(list []*mcp.Tool) {
	if f := u.svc.hooks.SaveTools; f != nil && len(list) > 0 {
		if b, err := json.Marshal(list); err == nil {
			f(u.id, b)
		}
	}
}

// knownTools is the last tool list of a connection whose sign-in expired.
func (s *Service) knownTools(ctx context.Context, c Connection, err error) []*mcp.Tool {
	if s.hooks.LoadTools == nil || !s.upstream(c).expired(err) {
		return nil
	}
	var list []*mcp.Tool
	if json.Unmarshal(s.hooks.LoadTools(ctx, c.ID), &list) != nil {
		return nil
	}
	return list
}
