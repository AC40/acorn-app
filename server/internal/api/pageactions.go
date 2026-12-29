package api

import (
	"errors"
	"net/http"

	"acorn/internal/domain"
	"acorn/internal/httpx"
	"acorn/internal/pages"
)

func (s *Server) pageActionRoutes() {
	s.device("GET /api/pages/{id}/data", s.pageActions)
	s.device("POST /api/pages/{id}/actions/{key}/run", s.runPageAction)
}

func actionError(err error) error {
	switch bad, invalid := errors.AsType[*pages.InvalidError](err); {
	case errors.Is(err, pages.ErrConfirm):
		return httpx.Err(409, "confirm_required", "Confirm what this button does first.", "")
	case errors.Is(err, pages.ErrBusy):
		return httpx.Err(409, "already_running", "This is still running.", "Wait until it is done.")
	case errors.Is(err, pages.ErrNoAction):
		return httpx.Err(404, "no_action", "This button is not on the page any more.", "The page changed. Open it again.")
	case invalid:
		return invalidErr(bad.Message)
	}
	return err
}

func (s *Server) pageActions(w http.ResponseWriter, r *http.Request) error {
	p, err := s.page(r)
	if err != nil {
		return err
	}
	var out struct {
		Actions []domain.PageAction `json:"actions"`
		Problem string              `json:"problem,omitempty"`
	}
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
		return actionError(err)
	}
	httpx.Write(w, 200, run)
	return nil
}
