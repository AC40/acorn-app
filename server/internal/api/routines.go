package api

import (
	"errors"
	"net/http"
	"strconv"

	"acorn/internal/domain"
	"acorn/internal/httpx"
	"acorn/internal/routines"
)

func (s *Server) routineRoutes() {
	s.device("GET /api/routines", s.listRoutines)
	s.device("GET /api/routines/week", s.routineWeek)
	s.device("POST /api/routines", s.createRoutine)
	s.device("PATCH /api/routines/{id}", s.patchRoutine)
	s.device("DELETE /api/routines/{id}", s.deleteRoutine)
	s.device("POST /api/routines/{id}/run", s.runRoutine)
	s.device("GET /api/routines/{id}/runs", s.routineRuns)
	s.device("POST /api/routines/{id}/runs/{runId}/stop", s.stopRoutineRun)
	s.device("GET /api/routines/{id}/reports", s.routineReports)
	s.device("DELETE /api/routines/{id}/reports", s.forgetReports)
	s.device("POST /api/items/{id}/routine-suggestion", s.answerSuggestion)
	s.device("GET /api/routines/{id}/triggers/{triggerId}/key", s.webhookKey)
	s.device("POST /api/routines/{id}/triggers/{triggerId}/key", s.newWebhookKey)
	s.device("PUT /api/routines/{id}/triggers/{triggerId}/signing-secret", s.setSigningSecret)
	s.device("DELETE /api/routines/{id}/triggers/{triggerId}/signing-secret", s.deleteSigningSecret)
	s.device("POST /api/routines/{id}/triggers/{triggerId}/check", s.checkWatch)
	s.public("POST /hooks/routines/{triggerId}", s.routineWebhook)
}

func (s *Server) stopRoutineRun(w http.ResponseWriter, r *http.Request) error {
	run, err := s.Routines.StopRun(r.Context(), r.PathValue("id"), r.PathValue("runId"))
	if errors.Is(err, routines.ErrNotRunning) {
		return httpx.Err(409, "not_running", "This run has already ended.", "Refresh the run history.")
	}
	if err != nil {
		return toNotFound(err, "run")
	}
	httpx.Write(w, 200, run)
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
	httpx.Write(w, 200, out)
	return nil
}

func (s *Server) newWebhookKey(w http.ResponseWriter, r *http.Request) error {
	key, err := s.Routines.NewWebhookKey(r.Context(), r.PathValue("id"), r.PathValue("triggerId"))
	if err != nil {
		return toNotFound(err, "webhook")
	}
	httpx.Write(w, 200, map[string]string{"key": key})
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
	httpx.Write(w, 200, map[string]string{"signingSecret": secret})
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
	if err := s.Routines.CheckSoon(r.Context(), r.PathValue("id"), r.PathValue("triggerId")); err != nil {
		return toNotFound(err, "routine")
	}
	httpx.Write(w, 202, map[string]bool{"started": true})
	return nil
}

// routineWebhook takes a webhook call (public: the key or a signature is
// the auth) and answers 202 with the queued run.
func (s *Server) routineWebhook(w http.ResponseWriter, r *http.Request) error {
	body, err := readBody(r, routines.MaxWebhookBody)
	if err != nil {
		return err
	}
	run, err := s.Routines.Webhook(r.Context(), r.PathValue("triggerId"), routines.WebhookRequest{
		Method: r.Method, Path: r.URL.Path, RawQuery: r.URL.RawQuery, Header: r.Header, Body: body})
	var rl *routines.RateLimitError
	switch {
	case errors.As(err, &rl):
		w.Header().Set("Retry-After", strconv.Itoa(int(rl.RetryAfter.Seconds()+0.999)))
		return httpx.Err(429, "rate_limited", "Too many calls of this routine.",
			"Wait "+strconv.Itoa(int(rl.RetryAfter.Seconds()+0.999))+" seconds. A routine takes "+strconv.Itoa(routines.WebhookRate)+" calls a minute.")
	case errors.Is(err, routines.ErrUnauthorized):
		return httpx.Err(401, "unauthorized", "The webhook key or signature is missing or wrong.",
			"Send the key as \"Authorization: Bearer <key>\" or \"X-Acorn-Key: <key>\".")
	case errors.Is(err, routines.ErrRoutineOff):
		return httpx.Err(409, "routine_off", "The routine or this webhook is turned off.", "Turn it on in Acorn.")
	case err != nil:
		return toNotFound(err, "webhook")
	}
	httpx.Write(w, 202, map[string]string{"runId": run.ID, "status": string(run.Status)})
	return nil
}

func (s *Server) listRoutines(w http.ResponseWriter, r *http.Request) error {
	botID, err := s.botID(r.Context(), r.URL.Query().Get("botId"))
	if err != nil {
		return err
	}
	rs, err := s.Routines.List(r.Context(), botID)
	if err != nil {
		return err
	}
	httpx.Write(w, 200, rs)
	return nil
}

func (s *Server) createRoutine(w http.ResponseWriter, r *http.Request) error {
	var in domain.RoutineInput
	if err := decode(r, &in); err != nil {
		return err
	}
	if b, err := s.Store.Bot(r.Context(), in.BotID); err == nil {
		in.BotID = b.ID
	}
	rt, err := s.Routines.Create(r.Context(), in, "user")
	if err != nil {
		return err
	}
	httpx.Write(w, 201, rt)
	return nil
}

func (s *Server) patchRoutine(w http.ResponseWriter, r *http.Request) error {
	var in domain.RoutinePatch
	if err := decode(r, &in); err != nil {
		return err
	}
	rt, err := s.Routines.Update(r.Context(), r.PathValue("id"), in)
	if err != nil {
		return toNotFound(err, "routine")
	}
	httpx.Write(w, 200, rt)
	return nil
}

func (s *Server) deleteRoutine(w http.ResponseWriter, r *http.Request) error {
	if err := s.Routines.Delete(r.Context(), r.PathValue("id")); err != nil {
		return toNotFound(err, "routine")
	}
	w.WriteHeader(204)
	return nil
}

func (s *Server) runRoutine(w http.ResponseWriter, r *http.Request) error {
	run, err := s.Routines.RunNow(r.Context(), r.PathValue("id"))
	if err != nil {
		return toNotFound(err, "routine")
	}
	httpx.Write(w, 202, run)
	return nil
}

func (s *Server) routineRuns(w http.ResponseWriter, r *http.Request) error {
	runs, err := s.Routines.Runs(r.Context(), r.PathValue("id"))
	if err != nil {
		return toNotFound(err, "routine")
	}
	httpx.Write(w, 200, runs)
	return nil
}

// routineReports lists what a routine told the user, newest first.
func (s *Server) routineReports(w http.ResponseWriter, r *http.Request) error {
	list, err := s.Routines.Reports(r.Context(), r.PathValue("id"))
	if err != nil {
		return toNotFound(err, "routine")
	}
	httpx.Write(w, 200, list)
	return nil
}

// forgetReports clears what a routine remembers.
func (s *Server) forgetReports(w http.ResponseWriter, r *http.Request) error {
	if err := s.Routines.ForgetReports(r.Context(), r.PathValue("id")); err != nil {
		return toNotFound(err, "routine")
	}
	w.WriteHeader(204)
	return nil
}

// answerSuggestion adds or declines a routine a bot suggested. With
// "routine" the user changed it before adding it.
func (s *Server) answerSuggestion(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Action  string               `json:"action"` // add | dismiss
		Routine *domain.RoutineInput `json:"routine"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if in.Action != "add" && in.Action != "dismiss" {
		return invalidErr("action must be add or dismiss")
	}
	it, made, err := s.Routines.AnswerSuggestion(r.Context(), r.PathValue("id"), in.Action == "add", in.Routine, s.Engine.TellLater)
	if errors.Is(err, routines.ErrAdded) {
		return httpx.Err(409, "already_added", "This routine was already added.", "You find it under Routines.")
	}
	if err != nil {
		return toNotFound(err, "suggestion")
	}
	httpx.Write(w, 200, map[string]any{"item": it, "routine": made})
	return nil
}
