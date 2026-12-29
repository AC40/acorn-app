package api

import (
	"errors"
	"net/http"

	"acorn/internal/appevents"
	"acorn/internal/appsources"
	"acorn/internal/domain"
	"acorn/internal/httpx"
	"acorn/internal/mailaccounts"
)

func (s *Server) eventSourceRoutes() {
	s.device("GET /api/event-sources", s.eventSources)
	s.device("POST /api/event-sources/sample", s.eventSample)
	s.device("GET /api/event-accounts/{id}/options", s.eventOptions)
}

func (s *Server) eventSources(w http.ResponseWriter, r *http.Request) error {
	accounts, err := s.Store.EventAccounts(r.Context())
	if err != nil {
		return err
	}
	httpx.Write(w, 200, map[string]any{"sources": appevents.Catalog(), "accounts": accounts})
	return nil
}

func sourceErr(err error) error {
	var bad appsources.InvalidError
	var mail *mailaccounts.UserError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &mail):
		return invalidErr(mail.Msg)
	case errors.As(err, &bad):
		return invalidErr(bad.Msg)
	case errors.Is(err, appevents.ErrSignIn):
		return httpx.Err(422, "sign_in", err.Error(), "Connect the account again.")
	case errors.Is(err, appevents.ErrGone):
		return httpx.Err(422, "not_found", err.Error(), "Check the name, or connect an account that may see it.")
	}
	return httpx.Err(502, "source_failed", err.Error(), "Try again in a moment.")
}

func (s *Server) eventOptions(w http.ResponseWriter, r *http.Request) error {
	if _, err := s.Store.EventAccount(r.Context(), r.PathValue("id")); err != nil {
		return toNotFound(err, "account")
	}
	o, err := s.Apps.Options(r.Context(), r.PathValue("id"))
	if err != nil {
		return sourceErr(err)
	}
	httpx.Write(w, 200, o)
	return nil
}

func (s *Server) eventSample(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		BotID string             `json:"botId"`
		Event domain.EventConfig `json:"event"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	out, err := s.Apps.Sample(r.Context(), in.BotID, in.Event)
	if err != nil {
		return sourceErr(err)
	}
	httpx.Write(w, 200, out)
	return nil
}
