package api

import (
	"errors"
	"net/http"

	"acorn/internal/doctor"
	"acorn/internal/httpx"
)

// The checks of "acorn doctor", for the app.

func (s *Server) doctorRoutes() {
	s.device("GET /api/doctor", s.runDoctor)
	s.device("POST /api/doctor/{id}/fix", s.fixProblem)
}

func (s *Server) runDoctor(w http.ResponseWriter, r *http.Request) error {
	httpx.Write(w, 200, map[string]any{"checks": s.Doctor.Run(r.Context())})
	return nil
}

func (s *Server) fixProblem(w http.ResponseWriter, r *http.Request) error {
	if err := s.Doctor.Fix(r.Context(), r.PathValue("id")); errors.Is(err, doctor.ErrCannotFix) {
		return httpx.Err(409, "not_possible", "The server cannot mend this by itself.", "Follow the hint of the check.")
	} else if err != nil {
		return err
	}
	return s.runDoctor(w, r)
}
