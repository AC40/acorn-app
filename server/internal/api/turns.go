package api

import (
	"errors"
	"net/http"

	"acorn/internal/domain"
	"acorn/internal/httpx"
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
	s.device("POST /api/items/{id}/stop", s.stopWork)
}

func (s *Server) retryTurn(w http.ResponseWriter, r *http.Request) error {
	it, err := s.Engine.RetryTurn(r.Context(), r.PathValue("id"))
	if err != nil {
		return err
	}
	httpx.Write(w, 200, it)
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
		return err
	}
	httpx.Write(w, 200, it)
	return nil
}

func (s *Server) getTurnSettings(w http.ResponseWriter, r *http.Request) error {
	httpx.Write(w, 200, s.Engine.TurnSettings(r.Context()))
	return nil
}

func (s *Server) putTurnSettings(w http.ResponseWriter, r *http.Request) error {
	var in domain.TurnSettings
	if err := decode(r, &in); err != nil {
		return err
	}
	if err := s.Engine.SetTurnSettings(r.Context(), in); err != nil {
		return err
	}
	httpx.Write(w, 200, in)
	return nil
}

func (s *Server) freshSession(w http.ResponseWriter, r *http.Request) error {
	queued, err := s.Engine.FreshSession(r.Context(), r.PathValue("id"))
	if err != nil {
		return toNotFound(err, "bot")
	}
	httpx.Write(w, 200, map[string]bool{"queued": queued})
	return nil
}

func (s *Server) undoFresh(w http.ResponseWriter, r *http.Request) error {
	if err := s.Engine.UndoFresh(r.Context(), r.PathValue("id")); err != nil {
		return toNotFound(err, "bot")
	}
	w.WriteHeader(204)
	return nil
}

func (s *Server) compactSession(w http.ResponseWriter, r *http.Request) error {
	queued, err := s.Engine.Compact(r.Context(), r.PathValue("id"))
	if err != nil {
		return toNotFound(err, "bot")
	}
	httpx.Write(w, 202, map[string]bool{"queued": queued})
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
	if err := in.Brain.Check(); err != nil {
		return invalidErr(err.Error())
	}
	p, err := s.Engine.PreviewSwitch(r.Context(), r.PathValue("id"), *in.Brain)
	if err != nil {
		return toNotFound(err, "bot")
	}
	httpx.Write(w, 200, p)
	return nil
}

func (s *Server) getSide(w http.ResponseWriter, r *http.Request) error {
	b, err := s.Store.Bot(r.Context(), r.PathValue("id"))
	if err != nil {
		return toNotFound(err, "bot")
	}
	side, err := s.Engine.Side(r.Context(), b.ID)
	if errors.Is(err, store.ErrNotFound) {
		httpx.Write(w, 200, map[string]any{"side": nil})
		return nil
	}
	if err != nil {
		return err
	}
	httpx.Write(w, 200, map[string]any{"side": side})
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
	httpx.Write(w, 201, map[string]any{"side": side, "item": it})
	return nil
}

func (s *Server) moveSide(w http.ResponseWriter, r *http.Request) error {
	it, err := s.Engine.MoveSide(r.Context(), r.PathValue("id"))
	if err != nil {
		return toNotFound(err, "side question")
	}
	httpx.Write(w, 200, map[string]any{"itemId": it.ID, "seq": it.Seq})
	return nil
}

func (s *Server) closeSide(w http.ResponseWriter, r *http.Request) error {
	if err := s.Engine.CloseSide(r.Context(), r.PathValue("id")); err != nil {
		return toNotFound(err, "side question")
	}
	w.WriteHeader(204)
	return nil
}

// stopWork ends one command or subagent of a running turn.
func (s *Server) stopWork(w http.ResponseWriter, r *http.Request) error {
	it, err := s.Engine.StopWork(r.Context(), r.PathValue("id"))
	if err != nil {
		return toNotFound(err, "item")
	}
	httpx.Write(w, 200, it)
	return nil
}
