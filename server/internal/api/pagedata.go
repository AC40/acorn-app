package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"acorn/internal/domain"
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
	s.device("PATCH /api/pages/{id}/data/{name}/columns", s.changePageColumns)
	s.device("GET /api/pages/{id}/data/{name}/changes", s.pageDataChanges)
	s.device("POST /api/pages/{id}/data/{name}/undo", s.undoPageData)
	s.device("POST /api/pages/{id}/actions/{key}/run", s.runPageAction)
}

// dataError maps the errors of page data to API errors.
func dataError(err error) error {
	var c *pages.Conflict
	trim := func(e error) string { return strings.TrimPrefix(err.Error(), e.Error()+": ") }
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
		return errf(409, "edit_conflict", who+" changed "+c.Column+" at the same time. It is now "+now+".", "Your value was not saved. Enter it again if it is the right one.")
	case errors.Is(err, pages.ErrRowGone):
		return errf(409, "row_gone", "This row was deleted in the meantime.", "Undo the deletion to bring it back.")
	case errors.Is(err, pages.ErrNoData):
		return errf(404, "no_data", "This table does not exist any more.", "Its bot may have deleted it. The page's history of changes can bring it back.")
	case errors.Is(err, pages.ErrConfirm):
		return errf(409, "confirm_required", "Confirm what this button does first.", "")
	case errors.Is(err, pages.ErrBusy):
		return errf(409, "already_running", "This is still running.", "Wait until it is done.")
	case errors.Is(err, pages.ErrNoAction):
		return errf(404, "no_action", "This button is not on the page any more.", "The page changed. Open it again.")
	case errors.Is(err, pages.ErrInvalid):
		// Said to the bot, too; without the names of its tools here.
		msg := trim(pages.ErrInvalid)
		if i := strings.Index(msg, " (data_"); i > 0 {
			msg = msg[:i]
		}
		return invalidErr(msg)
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
	if errors.Is(err, pages.ErrInvalid) {
		out.Problem = "The buttons of this page cannot be read."
	} else if err != nil {
		return err
	}
	out.Actions = domain.NonNil(out.Actions)
	writeJSON(w, 200, out)
	return nil
}

// GET /api/pages/{id}/data/{name}: a collection with all its rows, or the
// first ones (?limit=), so that a long table shows something at once.
func (s *Server) pageCollection(w http.ResponseWriter, r *http.Request) error {
	p, err := s.page(r)
	if err != nil {
		return err
	}
	limit := 0
	if v := r.URL.Query().Get("limit"); v != "" {
		if limit, err = strconv.Atoi(v); err != nil || limit < 1 {
			return invalidErr("limit must be a number from 1 on")
		}
	}
	c, rows, err := s.Store.FirstCollectionRows(r.Context(), p.ID, r.PathValue("name"), limit)
	if errors.Is(err, store.ErrNotFound) {
		return dataError(pages.ErrNoData)
	}
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]any{"collection": c, "rows": rows})
	return nil
}

// change answers a change of a collection with its event.
func (s *Server) changed(w http.ResponseWriter, ev domain.PageDataEvent, err error) error {
	if err != nil {
		return dataError(err)
	}
	writeJSON(w, 200, ev)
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

func (s *Server) changePageColumns(w http.ResponseWriter, r *http.Request) error {
	p, err := s.page(r)
	if err != nil {
		return err
	}
	var in pages.ColumnsInput
	if err := decode(r, &in); err != nil {
		return err
	}
	ev, err := s.Pages.ChangeColumns(r.Context(), p.ID, r.PathValue("name"), in, pages.UserActor(""))
	return s.changed(w, ev, err)
}

// GET /api/pages/{id}/data/{name}/changes?before=&limit=
func (s *Server) pageDataChanges(w http.ResponseWriter, r *http.Request) error {
	p, err := s.page(r)
	if err != nil {
		return err
	}
	var f store.ChangeFilter
	for k, dst := range map[string]*int64{"before": &f.BeforeRev, "after": &f.AfterRev} {
		if v := r.URL.Query().Get(k); v != "" {
			if *dst, err = strconv.ParseInt(v, 10, 64); err != nil || *dst < 0 {
				return invalidErr(k + " must be a rev number")
			}
		}
	}
	if v := r.URL.Query().Get("limit"); v != "" {
		if f.Limit, err = strconv.Atoi(v); err != nil || f.Limit < 1 {
			return invalidErr("limit must be a positive number")
		}
	}
	_, chs, err := s.Pages.Changes(r.Context(), p.ID, r.PathValue("name"), f)
	if err != nil {
		return dataError(err)
	}
	writeJSON(w, 200, chs)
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
	writeJSON(w, 200, struct {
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
	writeJSON(w, 200, run)
	return nil
}
