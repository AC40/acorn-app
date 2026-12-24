package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"acorn/internal/approvals"
	"acorn/internal/domain"
	"acorn/internal/store"
)

func (s *Server) getSafetySettings(w http.ResponseWriter, r *http.Request) error {
	writeJSON(w, 200, s.Approvals.SafetySettings(r.Context()))
	return nil
}

func (s *Server) patchSafetySettings(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Review *string         `json:"review"`
		Strict *bool           `json:"strict"`
		Brain  json.RawMessage `json:"brain"` // null = back to the bot's own
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	cur := s.Approvals.SafetySettings(r.Context())
	if in.Review != nil {
		cur.Review = *in.Review
	}
	if in.Strict != nil {
		cur.Strict = *in.Strict
	}
	if len(in.Brain) > 0 {
		cur.Brain = nil
		if string(in.Brain) != "null" {
			var b domain.Brain
			if json.Unmarshal(in.Brain, &b) != nil {
				return invalidErr("brain is not valid")
			}
			if !s.Engine.CanRun(b) {
				return errf(409, "brain_unavailable", "This brain is not set up on the server.", "Pick another one, or set it up under Settings › Brains.")
			}
			cur.Brain = &b
		}
	}
	if err := s.Approvals.SetSafetySettings(r.Context(), cur); err != nil {
		if errors.Is(err, approvals.ErrBadReview) {
			return invalidErr(err.Error())
		}
		return err
	}
	return s.getSafetySettings(w, r)
}

// listDecisions: GET /api/decisions?botId&by&decision&q&limit&before=<at>_<id>
func (s *Server) listDecisions(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	f := domain.AutoDecisionFilter{BotID: q.Get("botId"), By: q.Get("by"), Decision: q.Get("decision"), Query: q.Get("q")}
	if v := q.Get("limit"); v != "" {
		f.Limit, _ = strconv.Atoi(v)
	}
	if f.Limit <= 0 || f.Limit > 200 {
		f.Limit = 50
	}
	if v := q.Get("before"); v != "" {
		ms, id, ok := strings.Cut(v, "_")
		n, err := strconv.ParseInt(ms, 10, 64)
		if !ok || err != nil {
			return invalidErr("before is not valid")
		}
		t := time.UnixMilli(n)
		f.Before, f.BeforeID = &t, id
	}
	limit := f.Limit
	f.Limit++
	list, err := s.Store.AutoDecisions(r.Context(), f)
	if err != nil {
		return err
	}
	var next *string
	if len(list) > limit {
		list = list[:limit]
		last := list[limit-1]
		next = domain.Ptr(strconv.FormatInt(last.At.UnixMilli(), 10) + "_" + last.ID)
	}
	writeJSON(w, 200, map[string]any{"decisions": list, "next": next})
	return nil
}

func (s *Server) getDecision(w http.ResponseWriter, r *http.Request) error {
	d, err := s.Approvals.AutoDecision(r.Context(), r.PathValue("id"))
	if err != nil {
		return toNotFound(err, "decision")
	}
	writeJSON(w, 200, d)
	return nil
}

// ruleFromDecision makes a rule: from now on allow it, ask me, or block it.
func (s *Server) ruleFromDecision(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Action  string `json:"action"`
		Choice  string `json:"choice"`
		AllBots bool   `json:"allBots"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	rule, err := s.Approvals.RuleFromDecision(r.Context(), r.PathValue("id"), in.Action, in.Choice, in.AllBots)
	switch {
	case errors.Is(err, approvals.ErrNoRule):
		return errf(409, "no_rule", "This rule would change nothing: no rule can cover this action, or another rule already decides it.", "Look at your rules under Settings › Approvals.")
	case errors.Is(err, store.ErrNotFound):
		return notFoundErr("decision")
	case err != nil:
		return invalidErr(err.Error())
	}
	writeJSON(w, 201, rule)
	return nil
}

// overruleApproval lets the user allow what the safety check blocked.
func (s *Server) overruleApproval(w http.ResponseWriter, r *http.Request) error {
	ar, err := s.Approvals.Overrule(r.Context(), r.PathValue("id"), s.decidedBy(r))
	if errors.Is(err, store.ErrNotFound) {
		return errf(409, "not_blocked", "The safety check did not block this, or it was allowed already.", "")
	}
	if err != nil {
		return err
	}
	writeJSON(w, 200, ar)
	return nil
}
