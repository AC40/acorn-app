package api

import (
	"net/http"

	"acorn/internal/usage"
)

// voiceWorkerUsage takes what a call used so far, from the voice worker.
func (s *Server) voiceWorkerUsage(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Uses []usage.CallUse `json:"uses"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if err := s.Voice.Used(r.Context(), r.PathValue("id"), in.Uses); err != nil {
		return err
	}
	w.WriteHeader(204)
	return nil
}
