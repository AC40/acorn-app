package api

import (
	"errors"
	"net/http"

	"acorn/internal/bots"
	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/store"
)

// Turns that fail or are cut off, the session of a chat, and side questions
// (docs/PROTOCOL.md, "Turns that fail", "The session" and "Side questions").

func (s *Server) turnRoutes() {
	s.device("POST /api/items/{id}/retry", s.retryTurn)
	s.device("POST /api/items/{id}/recovery", s.setRecovery)
	s.device("GET /api/turn-settings", s.getTurnSettings)
	s.device("PUT /api/turn-settings", s.putTurnSettings)
	s.device("POST /api/bots/{id}/session/fresh", s.freshSession)
	s.device("POST /api/bots/{id}/session/fresh/undo", s.undoFresh)
	s.device("POST /api/bots/{id}/session/compact", s.compactSession)
	s.device("POST /api/bots/{id}/brain/preview", s.previewSwitch)
	s.device("GET /api/bots/{id}/side", s.getSide)
	s.device("POST /api/bots/{id}/side", s.askSide)
	s.device("POST /api/side/{id}/move", s.moveSide)
	s.device("DELETE /api/side/{id}", s.closeSide)
}

func (s *Server) retryTurn(w http.ResponseWriter, r *http.Request) error {
	it, err := s.Engine.RetryTurn(r.Context(), r.PathValue("id"))
	if err != nil {
		return turnErr(err)
	}
	writeJSON(w, 200, it)
	return nil
}

func (s *Server) setRecovery(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Auto *bool `json:"auto"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if in.Auto == nil {
		return invalidErr("auto is missing")
	}
	it, err := s.Engine.SetAutoResume(r.Context(), r.PathValue("id"), *in.Auto)
	if err != nil {
		return turnErr(err)
	}
	writeJSON(w, 200, it)
	return nil
}

func (s *Server) getTurnSettings(w http.ResponseWriter, r *http.Request) error {
	writeJSON(w, 200, s.Engine.TurnSettings(r.Context()))
	return nil
}

func (s *Server) putTurnSettings(w http.ResponseWriter, r *http.Request) error {
	var in domain.TurnSettings
	if err := decode(r, &in); err != nil {
		return err
	}
	if in.Fallback != nil {
		if err := bots.ValidBrain(*in.Fallback); err != nil {
			return err
		}
		if !s.Engine.CanRun(*in.Fallback) {
			return engine.ErrNoRuntime
		}
	}
	if err := s.Engine.SetTurnSettings(r.Context(), in); err != nil {
		return err
	}
	writeJSON(w, 200, in)
	return nil
}

func (s *Server) freshSession(w http.ResponseWriter, r *http.Request) error {
	queued, err := s.Engine.FreshSession(r.Context(), r.PathValue("id"))
	if err != nil {
		return turnErr(toNotFound(err, "bot"))
	}
	writeJSON(w, 200, map[string]bool{"queued": queued})
	return nil
}

func (s *Server) undoFresh(w http.ResponseWriter, r *http.Request) error {
	if err := s.Engine.UndoFresh(r.Context(), r.PathValue("id")); err != nil {
		return turnErr(toNotFound(err, "bot"))
	}
	w.WriteHeader(204)
	return nil
}

func (s *Server) compactSession(w http.ResponseWriter, r *http.Request) error {
	queued, err := s.Engine.Compact(r.Context(), r.PathValue("id"))
	if err != nil {
		return turnErr(toNotFound(err, "bot"))
	}
	writeJSON(w, 202, map[string]bool{"queued": queued})
	return nil
}

func (s *Server) previewSwitch(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Brain *domain.Brain `json:"brain"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if in.Brain == nil {
		return invalidErr("brain is missing")
	}
	p, err := s.Engine.PreviewSwitch(r.Context(), r.PathValue("id"), *in.Brain)
	if err != nil {
		return toNotFound(err, "bot")
	}
	writeJSON(w, 200, p)
	return nil
}

func (s *Server) getSide(w http.ResponseWriter, r *http.Request) error {
	b, err := s.Store.Bot(r.Context(), r.PathValue("id"))
	if err != nil {
		return toNotFound(err, "bot")
	}
	side, err := s.Engine.Side(r.Context(), b.ID)
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, 200, map[string]any{"side": nil})
		return nil
	}
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]any{"side": side})
	return nil
}

func (s *Server) askSide(w http.ResponseWriter, r *http.Request) error {
	var in messageBody
	if err := decode(r, &in); err != nil {
		return err
	}
	m, err := s.messageInput(r, &in)
	if err != nil {
		return err
	}
	side, it, err := s.Engine.AskSide(r.Context(), r.PathValue("id"), m)
	if err != nil {
		return toNotFound(err, "bot")
	}
	writeJSON(w, 201, map[string]any{"side": side, "item": it})
	return nil
}

func (s *Server) moveSide(w http.ResponseWriter, r *http.Request) error {
	it, err := s.Engine.MoveSide(r.Context(), r.PathValue("id"))
	if err != nil {
		return turnErr(toNotFound(err, "side question"))
	}
	writeJSON(w, 200, map[string]any{"itemId": it.ID, "seq": it.Seq})
	return nil
}

func (s *Server) closeSide(w http.ResponseWriter, r *http.Request) error {
	if err := s.Engine.CloseSide(r.Context(), r.PathValue("id")); err != nil {
		return toNotFound(err, "side question")
	}
	w.WriteHeader(204)
	return nil
}

func turnErr(err error) error {
	switch {
	case errors.Is(err, engine.ErrRetried):
		return errf(409, "already_retried", "The bot already went on with this.", "")
	case errors.Is(err, engine.ErrCannotRetry):
		return errf(409, "cannot_retry", "This cannot be tried again.", "Send the message again instead.")
	case errors.Is(err, engine.ErrNoReset):
		return errf(409, "no_reset_time", "It is not known when the limit starts again.", "Try again later.")
	case errors.Is(err, engine.ErrNothingToCompact):
		return errf(409, "nothing_to_compact", "There is nothing to compact yet.", "")
	case errors.Is(err, engine.ErrAlreadyFresh):
		return errf(409, "already_fresh", "The session is fresh already.", "")
	case errors.Is(err, engine.ErrCannotUndo):
		return errf(409, "cannot_undo", "The fresh session is in use already.", "The bot can still find earlier messages with its search.")
	case errors.Is(err, engine.ErrSideBusy):
		return errf(409, "side_busy", "The bot is still answering.", "Wait for the answer, or stop it first.")
	}
	return err
}
