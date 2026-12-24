package api

import (
	"errors"
	"net/http"

	"acorn/internal/engine"
)

// stopWork ends one command or subagent of a running turn.
func (s *Server) stopWork(w http.ResponseWriter, r *http.Request) error {
	it, err := s.Engine.StopWork(r.Context(), r.PathValue("id"))
	switch {
	case errors.Is(err, engine.ErrWorkEnded):
		return errf(409, "not_running", "This has ended already.", "There is nothing left to stop.")
	case errors.Is(err, engine.ErrCannotStopWork):
		return errf(409, "cannot_stop", "This cannot be stopped by itself.", "Stop the bot to end everything it does in this turn.")
	case err != nil:
		return toNotFound(err, "item")
	}
	writeJSON(w, 200, it)
	return nil
}
