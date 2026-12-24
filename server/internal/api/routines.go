package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"

	"acorn/internal/routines"
)

// --- run history, triggers, webhooks ---

func (s *Server) stopRoutineRun(w http.ResponseWriter, r *http.Request) error {
	run, err := s.Routines.StopRun(r.Context(), r.PathValue("id"), r.PathValue("runId"))
	if errors.Is(err, routines.ErrNotRunning) {
		return errf(409, "not_running", "This run has already ended.", "Refresh the run history.")
	}
	if err != nil {
		return toNotFound(err, "run")
	}
	writeJSON(w, 200, run)
	return nil
}

func (s *Server) webhookKey(w http.ResponseWriter, r *http.Request) error {
	key, signing, err := s.Routines.WebhookSecrets(r.Context(), r.PathValue("id"), r.PathValue("triggerId"))
	if err != nil {
		return toNotFound(err, "webhook")
	}
	out := map[string]any{"key": key, "signingSecret": nil}
	if signing != "" {
		out["signingSecret"] = signing
	}
	writeJSON(w, 200, out)
	return nil
}

func (s *Server) newWebhookKey(w http.ResponseWriter, r *http.Request) error {
	key, err := s.Routines.NewWebhookKey(r.Context(), r.PathValue("id"), r.PathValue("triggerId"))
	if err != nil {
		return toNotFound(err, "webhook")
	}
	writeJSON(w, 200, map[string]string{"key": key})
	return nil
}

func (s *Server) setSigningSecret(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Secret   string `json:"secret"`
		Generate bool   `json:"generate"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if in.Secret == "" && !in.Generate {
		return invalidErr("give a secret, or set generate to make one")
	}
	secret, err := s.Routines.SetWebhookSigningSecret(r.Context(), r.PathValue("id"), r.PathValue("triggerId"), in.Secret, in.Generate)
	if err != nil {
		return toNotFound(err, "webhook")
	}
	writeJSON(w, 200, map[string]string{"signingSecret": secret})
	return nil
}

func (s *Server) deleteSigningSecret(w http.ResponseWriter, r *http.Request) error {
	if _, err := s.Routines.SetWebhookSigningSecret(r.Context(), r.PathValue("id"), r.PathValue("triggerId"), "", false); err != nil {
		return toNotFound(err, "webhook")
	}
	w.WriteHeader(204)
	return nil
}

func (s *Server) checkWatch(w http.ResponseWriter, r *http.Request) error {
	routineID, triggerID := r.PathValue("id"), r.PathValue("triggerId")
	if _, err := s.Routines.Get(r.Context(), routineID); err != nil {
		return toNotFound(err, "routine")
	}
	// The check may take long (a tool call can wait for an approval); its
	// result arrives as routine.updated.
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 40*time.Minute)
		defer cancel()
		if err := s.Routines.CheckNow(ctx, routineID, triggerID); err != nil {
			s.Log.Warn("routines: check now", "routine", routineID, "err", err)
		}
	}()
	writeJSON(w, 202, map[string]bool{"started": true})
	return nil
}

// routineWebhook takes a webhook call (public: the key or a signature is
// the auth) and answers 202 with the queued run.
func (s *Server) routineWebhook(w http.ResponseWriter, r *http.Request) error {
	body, err := io.ReadAll(io.LimitReader(r.Body, routines.MaxWebhookBody+1))
	if err != nil {
		return errf(400, "bad_request", "The request body could not be read.", "Send the request again.")
	}
	if len(body) > routines.MaxWebhookBody {
		return errf(413, "too_large", "The request body is larger than 1 MB.", "Send less data, or a link to it.")
	}
	run, err := s.Routines.Webhook(r.Context(), r.PathValue("triggerId"), routines.WebhookRequest{
		Method: r.Method, Path: r.URL.Path, RawQuery: r.URL.RawQuery, Header: r.Header, Body: body})
	var rl *routines.RateLimitError
	switch {
	case errors.As(err, &rl):
		w.Header().Set("Retry-After", strconv.Itoa(int(rl.RetryAfter.Seconds()+0.999)))
		return errf(429, "rate_limited", "Too many calls of this routine.",
			"Wait "+strconv.Itoa(int(rl.RetryAfter.Seconds()+0.999))+" seconds. A routine takes "+strconv.Itoa(routines.WebhookRate)+" calls a minute.")
	case errors.Is(err, routines.ErrUnauthorized):
		return errf(401, "unauthorized", "The webhook key or signature is missing or wrong.",
			"Send the key as \"Authorization: Bearer <key>\" or \"X-Acorn-Key: <key>\".")
	case errors.Is(err, routines.ErrRoutineOff):
		return errf(409, "routine_off", "The routine or this webhook is turned off.", "Turn it on in Acorn.")
	case err != nil:
		return toNotFound(err, "webhook")
	}
	writeJSON(w, 202, map[string]string{"runId": run.ID, "status": run.Status})
	return nil
}
