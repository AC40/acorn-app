package api

import (
	"net/http"
)

// upkeepRoutes are what keeps bots and the server in order: the history of
// instructions, what memories reach a bot, file search and backups.
func (s *Server) upkeepRoutes() {
	s.device("GET /api/bots/{id}/instructions/history", s.instructionHistory)
	s.device("POST /api/bots/{id}/instructions/restore", s.restoreInstructions)
	s.device("GET /api/bots/{id}/memory-reach", s.memoryReach)
	s.device("GET /api/files/search", s.searchFiles)
	s.backupRoutes()
}

func (s *Server) instructionHistory(w http.ResponseWriter, r *http.Request) error {
	vs, err := s.Bots.InstructionHistory(r.Context(), r.PathValue("id"))
	if err != nil {
		return toNotFound(err, "bot")
	}
	writeJSON(w, 200, vs)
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
	writeJSON(w, 200, b)
	return nil
}

func (s *Server) memoryReach(w http.ResponseWriter, r *http.Request) error {
	b, err := s.Store.Bot(r.Context(), r.PathValue("id"))
	if err != nil {
		return toNotFound(err, "bot")
	}
	reach, err := s.Memory.Reach(r.Context(), b.ID)
	if err != nil {
		return err
	}
	writeJSON(w, 200, reach)
	return nil
}
