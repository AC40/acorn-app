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
	"acorn/internal/httpx"
	"acorn/internal/store"
)

func (s *Server) safetyRoutes() {
	s.device("POST /api/approvals/{id}/overrule", s.overruleApproval)
	s.device("GET /api/safety", s.getSafetySettings)
	s.device("PATCH /api/safety", s.patchSafetySettings)
	s.device("GET /api/decisions", s.listDecisions)
	s.device("GET /api/decisions/{id}", s.getDecision)
}

func (s *Server) getSafetySettings(w http.ResponseWriter, r *http.Request) error {
	httpx.Write(w, 200, s.Approvals.SafetySettings(r.Context()))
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
			if err := b.Check(); err != nil {
				return invalidErr(err.Error())
			}
			if !s.Engine.CanRun(b) {
				return httpx.Err(409, "brain_unavailable", "This brain is not set up on the server.", "Pick another one, or set it up under Settings › Brains.")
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
	f := domain.AutoDecisionFilter{BotID: q.Get("botId"), By: q.Get("by"), Decision: domain.RuleAction(q.Get("decision")), Query: q.Get("q")}
	limit, err := queryInt(r, "limit", 50, 0)
	if err != nil {
		return err
	}
	if limit == 0 || limit > 200 {
		limit = 50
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
	f.Limit = limit + 1 // one more shows whether there is a next page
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
	httpx.Write(w, 200, map[string]any{"decisions": list, "next": next})
	return nil
}

func (s *Server) getDecision(w http.ResponseWriter, r *http.Request) error {
	d, err := s.Approvals.AutoDecision(r.Context(), r.PathValue("id"))
	if err != nil {
		return toNotFound(err, "decision")
	}
	httpx.Write(w, 200, d)
	return nil
}

// overruleApproval lets the user allow what the safety check blocked.
func (s *Server) overruleApproval(w http.ResponseWriter, r *http.Request) error {
	if err := s.mayDecide(r, domain.DecisionAllowOnce); err != nil {
		return err
	}
	ar, err := s.Approvals.Overrule(r.Context(), r.PathValue("id"), decidedBy(r))
	if errors.Is(err, store.ErrNotFound) {
		return httpx.Err(409, "not_blocked", "The safety check did not block this, or it was allowed already.", "")
	}
	if err != nil {
		return err
	}
	httpx.Write(w, 200, ar)
	return nil
}
