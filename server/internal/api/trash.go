package api

import (
	"errors"
	"net/http"

	"acorn/internal/domain"
	"acorn/internal/httpx"
	"acorn/internal/store"
)

func (s *Server) trashRoutes() {
	s.device("GET /api/deleted", s.listDeleted)
	s.device("POST /api/deleted/{kind}/{id}/restore", s.restoreDeleted)
	s.device("DELETE /api/deleted/{kind}/{id}", s.purgeDeleted)
}

func (s *Server) listDeleted(w http.ResponseWriter, r *http.Request) error {
	ds, err := s.Trash.List(r.Context())
	if err != nil {
		return err
	}
	httpx.Write(w, 200, ds)
	return nil
}

func (s *Server) restoreDeleted(w http.ResponseWriter, r *http.Request) error {
	kind := r.PathValue("kind")
	res, err := s.Trash.Restore(r.Context(), kind, r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		return httpx.Err(404, "not_found", "That cannot be brought back any more.", "It was restored already or is gone for good.")
	}
	if errors.Is(err, store.ErrConflict) && kind == domain.DeletedSecret {
		return httpx.Err(409, "conflict", "There is a new secret with the same name.", "Rename or delete the new one, then undo again.")
	}
	if err != nil {
		return err
	}
	if kind == domain.DeletedMemory {
		if err := s.Memory.UserRestored(r.Context(), r.PathValue("id")); err != nil {
			return err
		}
	}
	httpx.Write(w, 200, res)
	return nil
}

func (s *Server) purgeDeleted(w http.ResponseWriter, r *http.Request) error {
	if err := s.Trash.Purge(r.Context(), r.PathValue("kind"), r.PathValue("id")); err != nil {
		return toNotFound(err, "deleted item")
	}
	w.WriteHeader(204)
	return nil
}
