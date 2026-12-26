package api

import (
	"net/http"

	"acorn/internal/domain"
	"acorn/internal/httpx"
	"acorn/internal/store"
)

type accessResult struct {
	Connection *domain.Connection `json:"connection,omitempty"`
	Secret     *domain.Secret     `json:"secret,omitempty"`
	Bots       []domain.Bot       `json:"bots"`
}

type accessInput struct {
	Kind  string `json:"kind"` // "connection" or "secret"
	ID    string `json:"id"`
	BotID string `json:"botId"` // "" = the "all bots" switch
	On    bool   `json:"on"`
}

// setAccess is the one way for the apps to change who may use a connection or
// a secret (see store/access.go).
func (s *Server) setAccess(w http.ResponseWriter, r *http.Request) error {
	var in accessInput
	if err := decode(r, &in); err != nil {
		return err
	}
	ctx := r.Context()
	botID, err := s.botID(ctx, in.BotID)
	if err != nil {
		return err
	}
	var out accessResult
	ch := store.AccessChange{BotID: botID, On: in.On}
	switch in.Kind {
	case "connection":
		c, err := s.Bots.SetConnectionAccess(ctx, in.ID, ch)
		if err != nil {
			return toNotFound(err, "connection")
		}
		out.Connection = &c
	case "secret":
		x, err := s.Bots.SetSecretAccess(ctx, in.ID, ch)
		if err != nil {
			return toNotFound(err, "secret")
		}
		out.Secret = &x
	default:
		return invalidErr("kind must be connection or secret")
	}
	if out.Bots, err = s.Bots.List(ctx); err != nil {
		return err
	}
	httpx.Write(w, 200, out)
	return nil
}
