package api

import (
	"errors"
	"net/http"
	"strconv"

	"acorn/internal/domain"
	"acorn/internal/httpx"
	"acorn/internal/pages"
	"acorn/internal/store"
)

func (s *Server) pageRoutes() {
	s.device("GET /api/pages", s.listPages)
	s.device("GET /api/pages/{id}", s.getPage)
	s.device("DELETE /api/pages/{id}", s.deletePage)
	s.device("GET /api/pages/{id}/versions", s.pageVersions)
	s.device("GET /api/pages/{id}/versions/{version}", s.pageVersion)
	s.device("POST /api/pages/{id}/restore", s.restorePage)
}

// GET /api/pages?botId=&q=&limit=
func (s *Server) listPages(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	f := store.PageFilter{Query: q.Get("q")}
	var err error
	if f.BotID, err = s.botID(r.Context(), q.Get("botId")); err != nil {
		return err
	}
	if f.Limit, err = queryInt(r, "limit", 0, 1); err != nil {
		return err
	}
	ps, err := s.Store.Pages(r.Context(), f)
	if err != nil {
		return err
	}
	for i := range ps {
		ps[i] = pages.Summary(ps[i])
	}
	httpx.Write(w, 200, ps)
	return nil
}

func (s *Server) page(r *http.Request) (domain.Page, error) {
	p, err := s.Store.Page(r.Context(), r.PathValue("id"))
	if err != nil {
		return p, toNotFound(err, "page")
	}
	if _, err := s.Store.Bot(r.Context(), p.BotID); err != nil {
		return p, toNotFound(err, "page") // the bot was deleted
	}
	return p, nil
}

// GET /api/pages/{id}
func (s *Server) getPage(w http.ResponseWriter, r *http.Request) error {
	p, err := s.page(r)
	if err != nil {
		return err
	}
	content := p.Content
	p = pages.Summary(p)
	p.Content = content
	httpx.Write(w, 200, p)
	return nil
}

// DELETE /api/pages/{id}
func (s *Server) deletePage(w http.ResponseWriter, r *http.Request) error {
	p, err := s.page(r)
	if err != nil {
		return err
	}
	if err := s.Pages.Delete(r.Context(), p); err != nil {
		return toNotFound(err, "page")
	}
	w.WriteHeader(204)
	return nil
}

// GET /api/pages/{id}/versions
func (s *Server) pageVersions(w http.ResponseWriter, r *http.Request) error {
	p, err := s.page(r)
	if err != nil {
		return err
	}
	vs, err := s.Store.PageVersions(r.Context(), p.ID)
	if err != nil {
		return err
	}
	httpx.Write(w, 200, vs)
	return nil
}

// GET /api/pages/{id}/versions/{version}
func (s *Server) pageVersion(w http.ResponseWriter, r *http.Request) error {
	p, err := s.page(r)
	if err != nil {
		return err
	}
	n, err := strconv.Atoi(r.PathValue("version"))
	if err != nil {
		return notFoundErr("version")
	}
	v, err := s.Store.PageVersion(r.Context(), p.ID, n)
	if err != nil {
		return toNotFound(err, "version")
	}
	httpx.Write(w, 200, v)
	return nil
}

// POST /api/pages/{id}/restore {version}
func (s *Server) restorePage(w http.ResponseWriter, r *http.Request) error {
	p, err := s.page(r)
	if err != nil {
		return err
	}
	var in struct {
		Version int `json:"version"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if in.Version < 1 {
		return invalidErr("version is required")
	}
	if in.Version == p.Version {
		httpx.Write(w, 200, pages.Summary(p))
		return nil
	}
	np, err := s.Pages.Restore(r.Context(), p.ID, in.Version)
	if errors.Is(err, store.ErrNotFound) {
		return httpx.Err(404, "not_found", "This version is no longer kept.", "Only the last 20 versions of a page are kept.")
	}
	if err != nil {
		return err
	}
	httpx.Write(w, 200, pages.Summary(np))
	return nil
}
