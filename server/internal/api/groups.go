package api

import (
	"net/http"

	"acorn/internal/domain"
	"acorn/internal/httpx"
)

func (s *Server) groupRoutes() {
	s.device("GET /api/groups", s.listGroups)
	s.device("POST /api/groups", s.createGroup)
	s.device("GET /api/groups/{id}", s.getGroup)
	s.device("PATCH /api/groups/{id}", s.patchGroup)
	s.device("DELETE /api/groups/{id}", s.deleteGroup)
}

func (s *Server) listGroups(w http.ResponseWriter, r *http.Request) error {
	gs, err := s.Groups.List(r.Context())
	if err != nil {
		return err
	}
	httpx.Write(w, 200, gs)
	return nil
}

func (s *Server) createGroup(w http.ResponseWriter, r *http.Request) error {
	var in domain.GroupInput
	if err := decode(r, &in); err != nil {
		return err
	}
	g, err := s.Groups.Create(r.Context(), in)
	if err != nil {
		return err
	}
	httpx.Write(w, 201, g)
	return nil
}

func (s *Server) getGroup(w http.ResponseWriter, r *http.Request) error {
	g, err := s.Groups.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		return toNotFound(err, "group")
	}
	httpx.Write(w, 200, g)
	return nil
}

func (s *Server) patchGroup(w http.ResponseWriter, r *http.Request) error {
	var in domain.GroupInput
	if err := decode(r, &in); err != nil {
		return err
	}
	g, err := s.Groups.Update(r.Context(), r.PathValue("id"), in)
	if err != nil {
		return toNotFound(err, "group")
	}
	httpx.Write(w, 200, g)
	return nil
}

func (s *Server) deleteGroup(w http.ResponseWriter, r *http.Request) error {
	if err := s.Groups.Delete(r.Context(), r.PathValue("id")); err != nil {
		return toNotFound(err, "group")
	}
	w.WriteHeader(204)
	return nil
}
