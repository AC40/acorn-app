package api

import (
	"errors"
	"net/http"
	"strconv"

	"acorn/internal/domain"
	"acorn/internal/pages"
	"acorn/internal/store"
)

func (s *Server) pagesOn() error {
	if s.Pages == nil {
		return errf(501, "not_configured", "Pages are not available on this server.", "Update the server.")
	}
	return nil
}

// GET /api/pages?botId=&q=&limit=
func (s *Server) listPages(w http.ResponseWriter, r *http.Request) error {
	if err := s.pagesOn(); err != nil {
		return err
	}
	q := r.URL.Query()
	f := store.PageFilter{Query: q.Get("q")}
	if id := q.Get("botId"); id != "" {
		b, err := s.Store.Bot(r.Context(), id)
		if err != nil {
			return toNotFound(err, "bot")
		}
		f.BotID = b.ID
	}
	if l := q.Get("limit"); l != "" {
		n, err := strconv.Atoi(l)
		if err != nil || n < 1 {
			return invalidErr("limit must be a positive number")
		}
		f.Limit = n
	}
	ps, err := s.Store.Pages(r.Context(), f)
	if err != nil {
		return err
	}
	for i := range ps {
		ps[i] = pages.Summary(ps[i])
	}
	writeJSON(w, 200, ps)
	return nil
}

func (s *Server) page(r *http.Request) (domain.Page, error) {
	if err := s.pagesOn(); err != nil {
		return domain.Page{}, err
	}
	p, err := s.Store.Page(r.Context(), r.PathValue("id"))
	if err != nil {
		return p, toNotFound(err, "page")
	}
	if _, err := s.Store.Bot(r.Context(), p.BotID); err != nil {
		return p, notFoundErr("page") // the bot was deleted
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
	writeJSON(w, 200, p)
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
	writeJSON(w, 200, vs)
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
	writeJSON(w, 200, v)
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
		writeJSON(w, 200, pages.Summary(p))
		return nil
	}
	np, err := s.Pages.Restore(r.Context(), p.ID, in.Version)
	if errors.Is(err, store.ErrNotFound) {
		return errf(404, "not_found", "This version is no longer kept.", "Only the last 20 versions of a page are kept.")
	}
	if err != nil {
		return err
	}
	writeJSON(w, 200, pages.Summary(np))
	return nil
}
