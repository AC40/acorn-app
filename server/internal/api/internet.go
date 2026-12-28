package api

import (
	"net/http"

	"acorn/internal/httpx"
)

func (s *Server) botInternet(w http.ResponseWriter, r *http.Request) error {
	bot, err := s.Bots.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		return err
	}
	httpx.Write(w, 200, s.Sites.State(r.Context(), bot))
	return nil
}
