package api

import (
	"errors"
	"net/http"

	"acorn/internal/approvals"
	"acorn/internal/domain"
	"acorn/internal/httpx"
)

const showsAllSteps = "X-Acorn-Shows-All-Steps"

func (s *Server) approvalRoutes() {
	s.device("GET /api/approvals", s.listApprovals)
	s.device("POST /api/approvals/{id}", s.decideApproval)
	s.device("POST /api/approvals/{id}/again", s.askAgain)
	s.device("GET /api/approval-settings", s.getApprovalSettings)
	s.device("PATCH /api/approval-settings", s.patchApprovalSettings)
}

func (s *Server) decideApproval(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Decision    string                  `json:"decision"`
		Note        string                  `json:"note"`
		Scope       *domain.RuleScope       `json:"scope"`
		Email       *approvals.EmailEdit    `json:"email"`
		Answers     []domain.QuestionAnswer `json:"answers"`
		Attachments []domain.AttachmentRef  `json:"attachments"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if err := s.mayDecide(r, in.Decision); err != nil {
		return err
	}
	if err := s.sawAllSteps(r, in.Decision); err != nil {
		return err
	}
	if err := s.checkUploads(r, in.Attachments); err != nil {
		return err
	}
	ar, err := s.Approvals.DecideWith(r.Context(), r.PathValue("id"), approvals.Answer{Decision: in.Decision, Note: in.Note,
		Scope: in.Scope, Email: in.Email, Answers: in.Answers, Attachments: in.Attachments}, decidedBy(r))
	if err != nil {
		return toNotFound(err, "approval")
	}
	httpx.Write(w, 200, ar)
	return nil
}

func (s *Server) sawAllSteps(r *http.Request, decision string) error {
	if r.Header.Get(showsAllSteps) != "" || decision != domain.DecisionAllowOnce && decision != domain.DecisionAllowAlways {
		return nil
	}
	ar, err := s.Store.ApprovalRequest(r.Context(), r.PathValue("id"))
	if err != nil {
		return toNotFound(err, "approval")
	}
	if ar.State == domain.ApprovalPending && approvals.OldAppsHideSteps(ar) {
		return httpx.Err(409, "app_too_old", "This version of Acorn is too old to allow this many steps. Update it, or allow this on a device with a newer version.",
			"You can still deny it here.")
	}
	return nil
}

func (s *Server) askAgain(w http.ResponseWriter, r *http.Request) error {
	ar, err := s.Engine.AskAgain(r.Context(), r.PathValue("id"))
	if err != nil {
		return toNotFound(err, "approval")
	}
	httpx.Write(w, 200, ar)
	return nil
}

func (s *Server) getApprovalSettings(w http.ResponseWriter, r *http.Request) error {
	httpx.Write(w, 200, s.Approvals.Settings(r.Context()))
	return nil
}

func (s *Server) patchApprovalSettings(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		WaitSeconds *int64 `json:"waitSeconds"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if in.WaitSeconds != nil {
		if err := s.Approvals.SetSettings(r.Context(), domain.ApprovalSettings{WaitSeconds: *in.WaitSeconds}); err != nil {
			if errors.Is(err, approvals.ErrBadWait) {
				return invalidErr(err.Error())
			}
			return err
		}
	}
	return s.getApprovalSettings(w, r)
}

func (s *Server) listApprovals(w http.ResponseWriter, r *http.Request) error {
	rs, err := s.Store.ApprovalRequests(r.Context(), domain.ApprovalState(r.URL.Query().Get("state")), 200)
	if err != nil {
		return err
	}
	httpx.Write(w, 200, rs)
	return nil
}
