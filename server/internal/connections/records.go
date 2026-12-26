package connections

import (
	"context"
	"strings"

	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/store"
)

// Live is the running side of connections.
type Live interface {
	// Invalidate stops a running connection after its settings changed or
	// it was deleted; the next use starts it with the current settings.
	Invalidate(connectionID string)
	// Removing is called just before a connection is deleted: it gives back
	// keys the server got for it by itself (T3 Code on this machine).
	Removing(ctx context.Context, connectionID string)
}

// Records creates, changes and deletes connections. It keeps no state.
type Records struct {
	Store *store.Store
	Bus   events.Publisher
	Live  Live
}

func valid(in domain.ConnectionInput) error {
	if strings.TrimSpace(in.Name) == "" {
		return domain.Invalid("a connection needs a name")
	}
	switch in.Transport {
	case "http":
		if in.URL == nil || !(strings.HasPrefix(*in.URL, "https://") || strings.HasPrefix(*in.URL, "http://")) {
			return domain.Invalid("an HTTP connection needs a URL that starts with https://")
		}
	case "stdio":
		if in.Command == nil || strings.TrimSpace(*in.Command) == "" {
			return domain.Invalid("a stdio connection needs a command")
		}
	default:
		return domain.Invalid("transport must be http or stdio")
	}
	for _, list := range [][]domain.NameValue{in.Headers, in.Env} {
		for _, nv := range list {
			if nv.Name == "" || (nv.Value == nil) == (nv.SecretRef == nil) {
				return domain.Invalid("each header and env entry needs a name and either a value or a secretRef")
			}
		}
	}
	return nil
}

func authOf(in domain.ConnectionInput) string {
	for _, h := range in.Headers {
		if strings.EqualFold(h.Name, "Authorization") {
			return "header"
		}
	}
	return "none"
}

// Create stores a new connection. Nobody has reached it yet.
func (r Records) Create(ctx context.Context, in domain.ConnectionInput) (domain.Connection, error) {
	if err := valid(in); err != nil {
		return domain.Connection{}, err
	}
	now := domain.Now()
	c := domain.Connection{ConnectionInput: in, ID: domain.NewID(), Status: "unknown", Auth: authOf(in),
		Tools: []domain.ConnectionTool{}, CreatedAt: now, UpdatedAt: now}
	if err := r.Store.CreateConnection(ctx, c); err != nil {
		return c, err
	}
	r.Bus.Publish(events.TypeConnection, c)
	return c, nil
}

// Update has change work on the current input, so that what it does not touch
// stays.
func (r Records) Update(ctx context.Context, id string, change func(*domain.ConnectionInput) error) (domain.Connection, error) {
	c, err := r.Store.Connection(ctx, id)
	if err != nil {
		return c, err
	}
	if err := change(&c.ConnectionInput); err != nil {
		return c, err
	}
	if err := valid(c.ConnectionInput); err != nil {
		return c, err
	}
	if c.Auth != "oauth" {
		c.Auth = authOf(c.ConnectionInput)
	}
	c.Status, c.UpdatedAt = "unknown", domain.Now()
	if err := r.Store.UpdateConnection(ctx, c); err != nil {
		return c, err
	}
	r.Live.Invalidate(c.ID)
	r.Bus.Publish(events.TypeConnection, c)
	return c, nil
}

// Delete removes a connection for good.
func (r Records) Delete(ctx context.Context, id string) error {
	if _, err := r.Store.Connection(ctx, id); err != nil {
		return err
	}
	r.Live.Removing(ctx, id)
	if err := r.Store.DeleteConnection(ctx, id); err != nil {
		return err
	}
	r.Live.Invalidate(id)
	return nil
}
