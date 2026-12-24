package api

import (
	"context"
	"net/http"
	"slices"

	"acorn/internal/domain"
	"acorn/internal/events"
)

// Who may use a connection or a secret is stored in two places: on the thing
// (botIds, null = all bots) and on the bot (connectionIds, secretIds). This
// endpoint is the one way for the apps to change it: afterwards both lists
// say what the user chose, whatever they said before.

type accessInput struct {
	Kind string `json:"kind"` // "connection" or "secret"
	ID   string `json:"id"`
	// BotID is one bot. Empty is the "all bots" switch: on counts for new
	// bots too, off takes it away from every bot.
	BotID string `json:"botId"`
	On    bool   `json:"on"`
}

type accessResult struct {
	Connection *domain.Connection `json:"connection,omitempty"`
	Secret     *domain.Secret     `json:"secret,omitempty"`
	Bots       []domain.Bot       `json:"bots"`
}

func (s *Server) setAccess(w http.ResponseWriter, r *http.Request) error {
	var in accessInput
	if err := decode(r, &in); err != nil {
		return err
	}
	s.accessMu.Lock()
	defer s.accessMu.Unlock()
	ctx := r.Context()
	bots, err := s.Store.Bots(ctx)
	if err != nil {
		return err
	}
	if in.BotID != "" && !slices.ContainsFunc(bots, func(b domain.Bot) bool { return b.ID == in.BotID }) {
		return notFoundErr("bot")
	}
	var out accessResult
	switch in.Kind {
	case "connection":
		c, err := s.Store.Connection(ctx, in.ID)
		if err != nil {
			return toNotFound(err, "connection")
		}
		c.BotIDs = accessList(bots, c.BotIDs, in, func(b domain.Bot) bool { return domain.ConnectionAttached(c, b) })
		c.UpdatedAt = domain.Now()
		if err := s.Store.UpdateConnection(ctx, c); err != nil {
			return err
		}
		// The connection's own list says it all now.
		for _, b := range bots {
			if slices.Contains(b.ConnectionIDs, c.ID) {
				ids := without(b.ConnectionIDs, c.ID)
				if _, err := s.Bots.Update(ctx, b.ID, domain.BotInput{ConnectionIDs: &ids}); err != nil {
					return err
				}
			}
		}
		s.Bus.Publish(events.TypeConnection, c)
		out.Connection = &c
	case "secret":
		x, err := s.Store.Secret(ctx, in.ID)
		if err != nil {
			return toNotFound(err, "secret")
		}
		x.BotIDs = accessList(bots, x.BotIDs, in, func(b domain.Bot) bool { return domain.SecretAllowed(x, b) })
		x.UpdatedAt = domain.Now()
		if err := s.Store.UpdateSecret(ctx, x, nil); err != nil {
			return err
		}
		if err := s.secretToBots(ctx, bots, x); err != nil {
			return err
		}
		out.Secret = &x
	default:
		return invalidErr("kind must be connection or secret")
	}
	if out.Bots, err = s.accessBots(ctx, bots); err != nil {
		return err
	}
	writeJSON(w, 200, out)
	return nil
}

// secretToBots brings the lists of the bots in line with the list of a secret:
// a bot with a list of its own has on it what it may use, and nothing else.
func (s *Server) secretToBots(ctx context.Context, bots []domain.Bot, x domain.Secret) error {
	for _, b := range bots {
		if b.SecretIDs == nil {
			continue
		}
		has, want := slices.Contains(b.SecretIDs, x.ID), x.BotIDs == nil || slices.Contains(x.BotIDs, b.ID)
		if has == want {
			continue
		}
		ids := without(b.SecretIDs, x.ID)
		if want {
			ids = append(ids, x.ID)
		}
		if _, err := s.Bots.Update(ctx, b.ID, domain.BotInput{SecretIDs: domain.Some(ids)}); err != nil {
			return err
		}
	}
	return nil
}

// chosenBots does the same after a secret was saved with a list of bots. A
// secret for all bots leaves the bots that choose their secrets alone.
func (s *Server) chosenBots(ctx context.Context, x domain.Secret) error {
	if x.BotIDs == nil {
		return nil
	}
	s.accessMu.Lock()
	defer s.accessMu.Unlock()
	bots, err := s.Store.Bots(ctx)
	if err != nil {
		return err
	}
	return s.secretToBots(ctx, bots, x)
}

// accessList is the new botIds of a thing. nil (all bots, also new
// ones) comes from "on for all bots", and stays when one more bot is turned on.
// A list names exactly the bots that may use the thing after the change.
func accessList(bots []domain.Bot, old []string, in accessInput, allowed func(domain.Bot) bool) []string {
	if in.On && (in.BotID == "" || old == nil) {
		return nil
	}
	ids := []string{}
	if in.BotID == "" {
		return ids
	}
	for _, b := range bots {
		on := allowed(b)
		if b.ID == in.BotID {
			on = in.On
		}
		if on {
			ids = append(ids, b.ID)
		}
	}
	return ids
}

func (s *Server) accessBots(ctx context.Context, bots []domain.Bot) ([]domain.Bot, error) {
	out := make([]domain.Bot, 0, len(bots))
	for _, b := range bots {
		now, err := s.Bots.Get(ctx, b.ID)
		if err != nil {
			return nil, err
		}
		out = append(out, now)
	}
	return out, nil
}

func without(ids []string, id string) []string {
	out := []string{}
	for _, x := range ids {
		if x != id {
			out = append(out, x)
		}
	}
	return out
}
