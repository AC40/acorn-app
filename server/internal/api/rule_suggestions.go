package api

import (
	"net/http"

	"acorn/internal/httpx"
)

func (s *Server) listRuleSuggestions(w http.ResponseWriter, r *http.Request) error {
	xs, err := s.Approvals.RuleSuggestions(r.Context())
	if err != nil {
		return err
	}
	httpx.Write(w, 200, xs)
	return nil
}

func (s *Server) answerRuleSuggestion(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Accept bool `json:"accept"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	rule, err := s.Approvals.AnswerSuggestion(r.Context(), r.PathValue("id"), in.Accept)
	if err != nil {
		return toNotFound(err, "suggestion")
	}
	if rule == nil {
		w.WriteHeader(204)
		return nil
	}
	httpx.Write(w, 201, rule)
	return nil
}
