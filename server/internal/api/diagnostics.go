package api

import (
	"context"
	"net/http"

	"acorn/internal/diag"
	"acorn/internal/httpx"
)

// Diagnostics is what the app needs for "Save Diagnostics…" and the detailed log.
type Diagnostics struct {
	Logs *diag.Logs
	Text func(ctx context.Context) (string, error)
}

func (s *Server) diagnosticsRoutes() {
	s.device("GET /api/diagnostics", func(w http.ResponseWriter, r *http.Request) error {
		text, err := s.Diagnostics.Text(r.Context())
		if err != nil {
			return err
		}
		httpx.Write(w, 200, map[string]string{"text": text})
		return nil
	})
	s.device("GET /api/log", s.logSettings)
	s.device("PATCH /api/log", func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			Detailed *bool `json:"detailed"`
		}
		if err := decode(r, &in); err != nil {
			return err
		}
		if in.Detailed != nil && *in.Detailed != s.Diagnostics.Logs.Detailed() {
			s.Diagnostics.Logs.SetDetailed(*in.Detailed)
			s.Log.Info("log: the user changed it", "detailed", *in.Detailed)
		}
		return s.logSettings(w, r)
	})
}

func (s *Server) logSettings(w http.ResponseWriter, _ *http.Request) error {
	httpx.Write(w, 200, map[string]bool{"detailed": s.Diagnostics.Logs.Detailed()})
	return nil
}
