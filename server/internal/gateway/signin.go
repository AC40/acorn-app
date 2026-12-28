package gateway

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"acorn/internal/domain"
)

type SignInRequest struct {
	domain.Session
	ConnectionID   string
	ConnectionName string
	TurnID         string
	NoWait         bool
}

type noWaitKey struct{}

func WithoutWaiting(ctx context.Context) context.Context {
	return context.WithValue(ctx, noWaitKey{}, true)
}

func noWait(ctx context.Context) bool { return ctx.Value(noWaitKey{}) != nil }

func (u *upstream) expired(err error) bool {
	var he *HumanError
	if !errors.As(err, &he) || he.State != "needs_auth" {
		return false
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.status.Auth == "oauth"
}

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
