package api

import (
	"errors"
	"net/http"

	"acorn/internal/domain"
	"acorn/internal/httpx"
	"acorn/internal/pages"
	"acorn/internal/store"
)

func (s *Server) pageDataRoutes() {
	s.device("GET /api/pages/{id}/data", s.pageData)
	s.device("GET /api/pages/{id}/data/{name}", s.pageCollection)
	s.device("DELETE /api/pages/{id}/data/{name}", s.dropPageCollection)
	s.device("POST /api/pages/{id}/data/{name}/rows", s.addPageRows)
	s.device("PATCH /api/pages/{id}/data/{name}/rows", s.updatePageRows)
	s.device("POST /api/pages/{id}/data/{name}/rows/delete", s.deletePageRows)
	s.device("GET /api/pages/{id}/data/{name}/changes", s.pageDataChanges)
	s.device("POST /api/pages/{id}/data/{name}/undo", s.undoPageData)
	s.device("POST /api/pages/{id}/actions/{key}/run", s.runPageAction)
}

// dataError maps the errors of page data to API errors.
func dataError(err error) error {
	var c *pages.Conflict
	var bad *pages.InvalidError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &c):
		who := "Your bot"
		if c.By.Type == domain.AuthorUser {
			who = "Another device"
		} else if n := domain.Deref(c.By.Name); n != "" {
			who = n
		}
		now := "“" + domain.Truncate(c.Current, 60) + "”"
		if c.Current == "" {
			now = "empty"
		}
		return httpx.Err(409, "edit_conflict", who+" changed "+c.Column+" at the same time. It is now "+now+".", "Your value was not saved. Enter it again if it is the right one.")
	case errors.Is(err, pages.ErrRowGone):
		return httpx.Err(409, "row_gone", "This row was deleted in the meantime.", "Undo the deletion to bring it back.")
	case errors.Is(err, pages.ErrNoData):
		return httpx.Err(404, "no_data", "This table does not exist any more.", "Its bot may have deleted it. The page's history of changes can bring it back.")
	case errors.Is(err, pages.ErrConfirm):
		return httpx.Err(409, "confirm_required", "Confirm what this button does first.", "")
	case errors.Is(err, pages.ErrBusy):
		return httpx.Err(409, "already_running", "This is still running.", "Wait until it is done.")
	case errors.Is(err, pages.ErrNoAction):
		return httpx.Err(404, "no_action", "This button is not on the page any more.", "The page changed. Open it again.")
	case errors.As(err, &bad):
		return invalidErr(bad.Message)
	}
	return err
}

// GET /api/pages/{id}/data: the collections of a page (without rows) and
// its buttons.
func (s *Server) pageData(w http.ResponseWriter, r *http.Request) error {
	p, err := s.page(r)
	if err != nil {
		return err
	}
	cs, err := s.Store.Collections(r.Context(), p.ID)
	if err != nil {
		return err
	}
	out := struct {
		Collections []domain.Collection `json:"collections"`
		Actions     []domain.PageAction `json:"actions"`
		Problem     string              `json:"problem,omitempty"`
	}{Collections: cs}
	out.Actions, err = s.Pages.Actions(r.Context(), p)
	if _, bad := errors.AsType[*pages.InvalidError](err); bad {
		out.Problem = "The buttons of this page cannot be read."
	} else if err != nil {
		return err
	}
	out.Actions = domain.NonNil(out.Actions)
	httpx.Write(w, 200, out)
	return nil
}

// GET /api/pages/{id}/data/{name}: a collection with all its rows, or the
// first ones (?limit=), so that a long table shows something at once.
func (s *Server) pageCollection(w http.ResponseWriter, r *http.Request) error {
	p, err := s.page(r)
	if err != nil {
		return err
	}
	limit, err := queryInt(r, "limit", 0, 1)
	if err != nil {
		return err
	}
	c, rows, err := s.Store.FirstCollectionRows(r.Context(), p.ID, r.PathValue("name"), limit)
	if errors.Is(err, store.ErrNotFound) {
		return dataError(pages.ErrNoData)
	}
	if err != nil {
		return err
	}
	httpx.Write(w, 200, map[string]any{"collection": c, "rows": rows})
	return nil
}

// change answers a change of a collection with its event.
func (s *Server) changed(w http.ResponseWriter, ev domain.PageDataEvent, err error) error {
	if err != nil {
		return dataError(err)
	}
	httpx.Write(w, 200, ev)
	return nil
}

func (s *Server) dropPageCollection(w http.ResponseWriter, r *http.Request) error {
	p, err := s.page(r)
	if err != nil {
		return err
	}
	ev, err := s.Pages.DropCollection(r.Context(), p.ID, r.PathValue("name"), pages.UserActor(""))
	return s.changed(w, ev, err)
}

func (s *Server) addPageRows(w http.ResponseWriter, r *http.Request) error {
	p, err := s.page(r)
	if err != nil {
		return err
	}
	var in struct {
		Rows []pages.AddRow `json:"rows"`
		Via  string         `json:"via"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	ev, err := s.Pages.AddRows(r.Context(), p.ID, r.PathValue("name"), in.Rows, pages.UserActor(in.Via))
	return s.changed(w, ev, err)
}

func (s *Server) updatePageRows(w http.ResponseWriter, r *http.Request) error {
	p, err := s.page(r)
	if err != nil {
		return err
	}
	var in struct {
		Rows []pages.RowEdit `json:"rows"`
		Via  string          `json:"via"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	ev, err := s.Pages.UpdateRows(r.Context(), p.ID, r.PathValue("name"), in.Rows, pages.UserActor(in.Via))
	return s.changed(w, ev, err)
}

func (s *Server) deletePageRows(w http.ResponseWriter, r *http.Request) error {
	p, err := s.page(r)
	if err != nil {
		return err
	}
	var in struct {
		IDs []string `json:"ids"`
		Via string   `json:"via"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	ev, err := s.Pages.DeleteRows(r.Context(), p.ID, r.PathValue("name"), in.IDs, pages.UserActor(in.Via))
	return s.changed(w, ev, err)
}

// GET /api/pages/{id}/data/{name}/changes?before=&limit=
func (s *Server) pageDataChanges(w http.ResponseWriter, r *http.Request) error {
	p, err := s.page(r)
	if err != nil {
		return err
	}
	before, err := queryInt(r, "before", 0, 0)
	if err != nil {
		return err
	}
	after, err := queryInt(r, "after", 0, 0)
	if err != nil {
		return err
	}
	limit, err := queryInt(r, "limit", 0, 1)
	if err != nil {
		return err
	}
	_, chs, err := s.Pages.Changes(r.Context(), p.ID, r.PathValue("name"),
		store.ChangeFilter{BeforeRev: int64(before), AfterRev: int64(after), Limit: limit})
	if err != nil {
		return dataError(err)
	}
	httpx.Write(w, 200, chs)
	return nil
}

// POST /api/pages/{id}/data/{name}/undo {changeId?}
func (s *Server) undoPageData(w http.ResponseWriter, r *http.Request) error {
	p, err := s.page(r)
	if err != nil {
		return err
	}
	var in struct {
		ChangeID string `json:"changeId"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	ev, kept, err := s.Pages.Undo(r.Context(), p.ID, r.PathValue("name"), in.ChangeID, pages.UserActor(""))
	if err != nil {
		return dataError(err)
	}
	httpx.Write(w, 200, struct {
		domain.PageDataEvent
		Kept int `json:"kept"`
	}{ev, kept})
	return nil
}

// POST /api/pages/{id}/actions/{key}/run {confirm?}
func (s *Server) runPageAction(w http.ResponseWriter, r *http.Request) error {
	p, err := s.page(r)
	if err != nil {
		return err
	}
	var in struct {
		Confirm bool `json:"confirm"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	run, err := s.Pages.RunAction(r.Context(), p, r.PathValue("key"), in.Confirm)
	if err != nil {
		return dataError(err)
	}
	httpx.Write(w, 200, run)
	return nil
}
