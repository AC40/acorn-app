package api

import (
	"net/http"

	"acorn/internal/backup"
	"acorn/internal/httpx"
)

func (s *Server) patchOffsite(w http.ResponseWriter, r *http.Request) error {
	var in backup.OffsitePatch
	if err := decode(r, &in); err != nil {
		return err
	}
	if err := s.Backups.SetOffsite(r.Context(), in); err != nil {
		return err
	}
	return s.backupsNow(w, r, 200)
}

func (s *Server) testOffsite(w http.ResponseWriter, r *http.Request) error {
	var in backup.OffsitePatch
	if err := decodeOptional(r, &in); err != nil {
		return err
	}
	if err := s.Backups.TestOffsite(r.Context(), in); err != nil {
		return err
	}
	return s.backupsNow(w, r, 200)
}

func (s *Server) copyOffsite(w http.ResponseWriter, r *http.Request) error {
	if err := s.Backups.CopyNow(r.Context()); err != nil {
		return err
	}
	return s.backupsNow(w, r, 202)
}

func (s *Server) listCopies(w http.ResponseWriter, r *http.Request) error {
	cs, err := s.Backups.Copies(r.Context())
	if err != nil {
		return err
	}
	httpx.Write(w, 200, cs)
	return nil
}

func (s *Server) fetchCopy(w http.ResponseWriter, r *http.Request) error {
	if err := s.Backups.Fetch(r.Context(), r.PathValue("name")); err != nil {
		return err
	}
	return s.backupsNow(w, r, 202)
}
