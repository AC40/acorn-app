package api

import (
	"errors"
	"net/http"
	"slices"

	"acorn/internal/approvals"
	"acorn/internal/domain"
	"acorn/internal/httpx"
)

func (s *Server) ruleRoutes() {
	s.device("POST /api/decisions/{id}/rule", s.ruleFromDecision)
	s.device("GET /api/approval-rules", s.listRules)
	s.device("POST /api/approval-rules", s.createRule)
	s.device("POST /api/approval-rules/preview", s.previewRule)
	s.device("PATCH /api/approval-rules/{id}", s.patchRule)
	s.device("DELETE /api/approval-rules/{id}", s.deleteRule)
	s.device("GET /api/rule-suggestions", s.listRuleSuggestions)
	s.device("POST /api/rule-suggestions/{id}", s.answerRuleSuggestion)
}

func (s *Server) listRules(w http.ResponseWriter, r *http.Request) error {
	rs, err := s.Approvals.Rules(r.Context())
	if err != nil {
		return err
	}
	if r.URL.Query().Get("ended") != "1" {
		// An app that does not know ends would show an ended rule as one that counts.
		rs = slices.DeleteFunc(rs, func(x domain.ApprovalRule) bool { return x.EndedAt != nil })
	}
	httpx.Write(w, 200, rs)
	return nil
}

func (s *Server) createRule(w http.ResponseWriter, r *http.Request) error {
	var in domain.ApprovalRuleInput
	if err := decode(r, &in); err != nil {
		return err
	}
	rule, err := s.Approvals.CreateRule(r.Context(), in)
	if err != nil {
		return err
	}
	httpx.Write(w, 201, rule)
	return nil
}

func (s *Server) patchRule(w http.ResponseWriter, r *http.Request) error {
	var in domain.ApprovalRuleInput
	if err := decode(r, &in); err != nil {
		return err
	}
	rule, err := s.Approvals.UpdateRule(r.Context(), r.PathValue("id"), in)
	if err != nil {
		return toNotFound(err, "rule")
	}
	httpx.Write(w, 200, rule)
	return nil
}

func (s *Server) deleteRule(w http.ResponseWriter, r *http.Request) error {
	if err := s.Approvals.DeleteRule(r.Context(), r.PathValue("id")); err != nil {
		return toNotFound(err, "rule")
	}
	w.WriteHeader(204)
	return nil
}

// ruleFromDecision makes a rule: from now on allow it, ask me, or block it.
func (s *Server) ruleFromDecision(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Action domain.RuleAction `json:"action"`
		domain.RuleScope
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	rule, err := s.Approvals.RuleFromDecision(r.Context(), r.PathValue("id"), in.Action, in.RuleScope)
	if errors.Is(err, approvals.ErrNoRule) {
		return httpx.Err(409, "no_rule", "This rule would change nothing: no rule can cover this action, or another rule already decides it.", "Look at your rules under Settings › Approvals.")
	}
	if err != nil {
		return toNotFound(err, "decision")
	}
	httpx.Write(w, 201, rule)
	return nil
}
