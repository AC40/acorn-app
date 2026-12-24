package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"time"

	"acorn/internal/appevents"
	"acorn/internal/appsources"
	"acorn/internal/domain"
	"acorn/internal/mailaccounts"
	"acorn/internal/mailbox"
	"acorn/internal/routines"
)

// --- apps whose events start routines ---

// eventSources lists the apps with their events and filters, and the
// accounts the user connected.
func (s *Server) eventSources(w http.ResponseWriter, r *http.Request) error {
	accounts, err := s.Store.EventAccounts(r.Context())
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]any{"sources": appevents.Catalog(), "accounts": accounts})
	return nil
}

// mailProvider says how the mailbox of an address is reached.
func (s *Server) mailProvider(w http.ResponseWriter, r *http.Request) error {
	p, known := mailbox.Guess(r.URL.Query().Get("address"))
	if p.Auth != "" && p.Unsupported == "" { // apps that ask here only know passwords
		p.Unsupported = p.Name + " has its own sign-in. Add this address in Settings › Connections."
	}
	writeJSON(w, 200, map[string]any{"provider": p, "known": known})
	return nil
}

// sourceErr turns an error of an app into an answer with words for the user.
func sourceErr(err error) error {
	var bad appsources.InvalidError
	var limit *appevents.LimitError
	var mail *mailaccounts.UserError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &mail):
		return invalidErr(mail.Msg)
	case errors.As(err, &bad):
		return invalidErr(bad.Msg)
	case errors.Is(err, appevents.ErrSignIn):
		return errf(422, "sign_in", err.Error(), "Connect the account again.")
	case errors.Is(err, appevents.ErrGone):
		return errf(422, "not_found", err.Error(), "Check the name, or connect an account that may see it.")
	case errors.As(err, &limit):
		return errf(429, "rate_limited", err.Error(), "Try again then.")
	}
	return errf(502, "source_failed", err.Error(), "Try again in a moment.")
}

func (s *Server) connectEventAccount(w http.ResponseWriter, r *http.Request) error {
	var in appsources.AccountInput
	if err := decode(r, &in); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	a, err := s.Apps.Connect(ctx, in)
	if err != nil {
		return sourceErr(err)
	}
	writeJSON(w, 201, a)
	return nil
}

func (s *Server) deleteEventAccount(w http.ResponseWriter, r *http.Request) error {
	if err := s.Apps.Disconnect(r.Context(), r.PathValue("id")); err != nil {
		return toNotFound(err, "account")
	}
	w.WriteHeader(204)
	return nil
}

func (s *Server) eventOptions(w http.ResponseWriter, r *http.Request) error {
	if _, err := s.Store.EventAccount(r.Context(), r.PathValue("id")); err != nil {
		return toNotFound(err, "account")
	}
	o, err := s.Apps.Options(r.Context(), r.PathValue("id"))
	if err != nil {
		return sourceErr(err)
	}
	writeJSON(w, 200, o)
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
	writeJSON(w, 200, out)
	return nil
}

// eventWebhook takes a call of GitHub or Linear (public: the signature is
// the auth).
func (s *Server) eventWebhook(w http.ResponseWriter, r *http.Request) error {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxAppWebhook+1))
	if err != nil {
		return errf(400, "bad_request", "The request body could not be read.", "Send the request again.")
	}
	if len(body) > maxAppWebhook {
		return errf(413, "too_large", "The request body is too large.", "Send less data.")
	}
	err = s.Routines.EventWebhook(r.Context(), r.PathValue("triggerId"), routines.WebhookRequest{Header: r.Header, Body: body})
	var bad appsources.InvalidError
	switch {
	case errors.Is(err, routines.ErrUnauthorized):
		return errf(401, "unauthorized", "The signature is missing or wrong.", "Enter the same secret in Acorn and in the app.")
	case errors.As(err, &bad):
		return invalidErr(bad.Msg)
	case err != nil:
		return toNotFound(err, "webhook")
	}
	w.WriteHeader(204)
	return nil
}

// maxAppWebhook: GitHub sends up to 25 MB, but a payload of the events here
// is far smaller.
const maxAppWebhook = 5 << 20
