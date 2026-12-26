package api

import (
	"net/http"

	"acorn/internal/domain"
	"acorn/internal/httpx"
)

// previewRule tells what a rule would have matched. It stores nothing.
func (s *Server) previewRule(w http.ResponseWriter, r *http.Request) error {
	var in domain.ApprovalRuleInput
	if err := decode(r, &in); err != nil {
		return err
	}
	out, err := s.Approvals.PreviewRule(r.Context(), in)
	if err != nil {
		return err
	}
	httpx.Write(w, 200, out)
	return nil
}
