package api

import (
	"context"
	"net/http"

	"acorn/internal/bots"
	"acorn/internal/domain"
	"acorn/internal/httpx"
)

func (s *Server) botRoutes() {
	s.device("GET /api/bots", s.listBots)
	s.device("POST /api/bots", s.createBot)
	s.device("GET /api/bots/{id}", s.getBot)
	s.device("PATCH /api/bots/{id}", s.patchBot)
	s.device("DELETE /api/bots/{id}", s.deleteBot)
	s.device("POST /api/bots/{id}/brain", s.switchBrain)
	s.device("GET /api/bots/{id}/internet", s.botInternet)
	s.device("GET /api/bot-templates", s.templates)
	s.device("POST /api/avatar-shapes", s.drawShapes)
	s.device("POST /api/bots/{id}/duplicate", s.duplicateBot)
	s.device("GET /api/bots/{id}/instructions/history", s.instructionHistory)
	s.device("POST /api/bots/{id}/instructions/restore", s.restoreInstructions)
}

func (s *Server) listBots(w http.ResponseWriter, r *http.Request) error {
	bs, err := s.Bots.List(r.Context())
	if err != nil {
		return err
	}
	httpx.Write(w, 200, bs)
	return nil
}

func (s *Server) createBot(w http.ResponseWriter, r *http.Request) error {
	var in domain.BotInput
	if err := decode(r, &in); err != nil {
		return err
	}
	b, err := s.Bots.Create(r.Context(), in)
	if err != nil {
		return err
	}
	httpx.Write(w, 201, b)
	return nil
}

func (s *Server) getBot(w http.ResponseWriter, r *http.Request) error {
	b, err := s.Bots.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		return toNotFound(err, "bot")
	}
	httpx.Write(w, 200, b)
	return nil
}

func (s *Server) patchBot(w http.ResponseWriter, r *http.Request) error {
	var in domain.BotInput
	if err := decode(r, &in); err != nil {
		return err
	}
	b, err := s.Bots.Update(r.Context(), r.PathValue("id"), in)
	if err != nil {
		return toNotFound(err, "bot")
	}
	httpx.Write(w, 200, b)
	return nil
}

// botID is the id of the bot that a request names by its id or handle. "",
// which mostly stands for all bots, stays "".
func (s *Server) botID(ctx context.Context, ref string) (string, error) {
	if ref == "" {
		return "", nil
	}
	b, err := s.Store.Bot(ctx, ref)
	return b.ID, toNotFound(err, "bot")
}

func (s *Server) deleteBot(w http.ResponseWriter, r *http.Request) error {
	if err := s.Bots.Delete(r.Context(), r.PathValue("id")); err != nil {
		return toNotFound(err, "bot")
	}
	w.WriteHeader(204)
	return nil
}

func (s *Server) switchBrain(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Brain *domain.Brain `json:"brain"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if in.Brain == nil {
		return invalidErr("brain is missing")
	}
	b, err := s.Bots.SwitchBrain(r.Context(), r.PathValue("id"), *in.Brain)
	if err != nil {
		return toNotFound(err, "bot")
	}
	httpx.Write(w, 200, b)
	return nil
}

func (s *Server) templates(w http.ResponseWriter, r *http.Request) error {
	httpx.Write(w, 200, bots.Templates())
	return nil
}

func (s *Server) duplicateBot(w http.ResponseWriter, r *http.Request) error {
	var in bots.DuplicateInput
	if err := decode(r, &in); err != nil {
		return err
	}
	b, err := s.Bots.Duplicate(r.Context(), r.PathValue("id"), in)
	if err != nil {
		return toNotFound(err, "bot")
	}
	httpx.Write(w, 201, b)
	return nil
}

func (s *Server) instructionHistory(w http.ResponseWriter, r *http.Request) error {
	vs, err := s.Bots.InstructionHistory(r.Context(), r.PathValue("id"))
	if err != nil {
		return toNotFound(err, "bot")
	}
	httpx.Write(w, 200, vs)
	return nil
}

func (s *Server) restoreInstructions(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Version int `json:"version"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	b, err := s.Bots.RestoreInstructions(r.Context(), r.PathValue("id"), in.Version)
	if err != nil {
		return toNotFound(err, "version")
	}
	httpx.Write(w, 200, b)
	return nil
}
