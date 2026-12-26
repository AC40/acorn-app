package api

import (
	"net/http"

	"acorn/internal/features"
	"acorn/internal/httpx"
)

func (s *Server) featureRoutes() {
	s.device("GET /api/features", func(w http.ResponseWriter, r *http.Request) error {
		httpx.Write(w, 200, features.State{Off: features.Off(r.Context(), s.Store)})
		return nil
	})
	s.device("PATCH /api/features", func(w http.ResponseWriter, r *http.Request) error {
		var want map[string]bool
		if err := decode(r, &want); err != nil {
			return err
		}
		st, err := features.Set(r.Context(), s.Store, s.Bus, want, s.FeatureChanged)
		if err != nil {
			return err
		}
		httpx.Write(w, 200, st)
		return nil
	})
}
