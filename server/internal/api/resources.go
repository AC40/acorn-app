package api

import (
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"acorn/internal/approvals"
	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/store"
)

// --- memory ---

func (s *Server) listMemories(w http.ResponseWriter, r *http.Request) error {
	b, err := s.Store.Bot(r.Context(), r.PathValue("id"))
	if err != nil {
		return toNotFound(err, "bot")
	}
	ms, err := s.Memory.List(r.Context(), b.ID, r.URL.Query().Get("q"))
	if err != nil {
		return err
	}
	writeJSON(w, 200, ms)
	return nil
}

func (s *Server) createMemory(w http.ResponseWriter, r *http.Request) error {
	b, err := s.Store.Bot(r.Context(), r.PathValue("id"))
	if err != nil {
		return toNotFound(err, "bot")
	}
	var in struct {
		Content string `json:"content"`
		Kind    string `json:"kind"`
		Shared  bool   `json:"shared"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	owner := b.ID
	if in.Shared {
		owner = ""
	}
	m, err := s.Memory.Save(r.Context(), owner, in.Kind, in.Content, domain.SourceUser)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return err
		}
		return invalidErr(err.Error())
	}
	s.Memory.UserChanged(r.Context(), domain.Memory{}, m)
	writeJSON(w, 201, m)
	return nil
}

func (s *Server) patchMemory(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Content *string `json:"content"`
		Pinned  *bool   `json:"pinned"`
		Kind    *string `json:"kind"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	before, _ := s.Memory.Get(r.Context(), r.PathValue("id"))
	m, err := s.Memory.Update(r.Context(), r.PathValue("id"), in.Content, in.Pinned, in.Kind)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return notFoundErr("memory")
		}
		return invalidErr(err.Error())
	}
	s.Memory.UserChanged(r.Context(), before, m)
	writeJSON(w, 200, m)
	return nil
}

func (s *Server) deleteMemory(w http.ResponseWriter, r *http.Request) error {
	before, _ := s.Memory.Get(r.Context(), r.PathValue("id"))
	if err := s.Memory.Forget(r.Context(), r.PathValue("id")); err != nil {
		return toNotFound(err, "memory")
	}
	s.Memory.UserChanged(r.Context(), before, domain.Memory{})
	s.Bus.Publish(events.TypeDeletedChanged, struct{}{})
	w.WriteHeader(204)
	return nil
}

// --- routines ---

func (s *Server) listRoutines(w http.ResponseWriter, r *http.Request) error {
	botID := r.URL.Query().Get("botId")
	if botID != "" {
		b, err := s.Store.Bot(r.Context(), botID)
		if err != nil {
			return toNotFound(err, "bot")
		}
		botID = b.ID
	}
	rs, err := s.Routines.List(r.Context(), botID)
	if err != nil {
		return err
	}
	writeJSON(w, 200, rs)
	return nil
}

func (s *Server) createRoutine(w http.ResponseWriter, r *http.Request) error {
	var in domain.RoutineInput
	if err := decode(r, &in); err != nil {
		return err
	}
	if b, err := s.Store.Bot(r.Context(), in.BotID); err == nil {
		in.BotID = b.ID
	}
	rt, err := s.Routines.Create(r.Context(), in, "user")
	if err != nil {
		return err
	}
	writeJSON(w, 201, rt)
	return nil
}

func (s *Server) patchRoutine(w http.ResponseWriter, r *http.Request) error {
	var in domain.RoutinePatch
	if err := decode(r, &in); err != nil {
		return err
	}
	rt, err := s.Routines.Update(r.Context(), r.PathValue("id"), in)
	if err != nil {
		return toNotFound(err, "routine")
	}
	writeJSON(w, 200, rt)
	return nil
}

func (s *Server) deleteRoutine(w http.ResponseWriter, r *http.Request) error {
	if err := s.Routines.Delete(r.Context(), r.PathValue("id")); err != nil {
		return toNotFound(err, "routine")
	}
	w.WriteHeader(204)
	return nil
}

func (s *Server) runRoutine(w http.ResponseWriter, r *http.Request) error {
	run, err := s.Routines.RunNow(r.Context(), r.PathValue("id"))
	if err != nil {
		return toNotFound(err, "routine")
	}
	writeJSON(w, 202, run)
	return nil
}

func (s *Server) routineRuns(w http.ResponseWriter, r *http.Request) error {
	runs, err := s.Routines.Runs(r.Context(), r.PathValue("id"))
	if err != nil {
		return toNotFound(err, "routine")
	}
	writeJSON(w, 200, runs)
	return nil
}

// --- approvals ---

func (s *Server) listApprovals(w http.ResponseWriter, r *http.Request) error {
	rs, err := s.Store.ApprovalRequests(r.Context(), r.URL.Query().Get("state"), 200)
	if err != nil {
		return err
	}
	writeJSON(w, 200, rs)
	return nil
}

func (s *Server) listRules(w http.ResponseWriter, r *http.Request) error {
	rs, err := s.Store.Rules(r.Context())
	if err != nil {
		return err
	}
	writeJSON(w, 200, rs)
	return nil
}

func (s *Server) applyRule(rule *domain.ApprovalRule, in domain.ApprovalRuleInput, r *http.Request) error {
	if in.BotID.Set {
		if in.BotID.Null || in.BotID.Value == "" {
			rule.BotID = nil
		} else {
			b, err := s.Store.Bot(r.Context(), in.BotID.Value)
			if err != nil {
				return invalidErr("unknown bot " + in.BotID.Value)
			}
			rule.BotID = &b.ID
		}
	}
	if in.Match != nil {
		// An old client does not know "exact" and sends the rule back
		// without it. The same text would then become a wildcard pattern,
		// which can cover more; so the same pattern stays exact.
		exact := in.Match.Exact || (rule.Match.Exact && in.Match.Pattern == rule.Match.Pattern)
		rule.Match = *in.Match
		rule.Match.Exact = exact
	}
	if in.Action != nil {
		rule.Action = *in.Action
	}
	if in.Description != nil {
		rule.Description = *in.Description
	}
	if err := approvals.ValidateRule(*rule); err != nil {
		return invalidErr(err.Error())
	}
	return nil
}

func (s *Server) createRule(w http.ResponseWriter, r *http.Request) error {
	var in domain.ApprovalRuleInput
	if err := decode(r, &in); err != nil {
		return err
	}
	rule := domain.ApprovalRule{ID: domain.NewID(), CreatedAt: domain.Now()}
	if err := s.applyRule(&rule, in, r); err != nil {
		return err
	}
	if err := s.Store.CreateRule(r.Context(), rule); err != nil {
		return err
	}
	writeJSON(w, 201, rule)
	return nil
}

func (s *Server) patchRule(w http.ResponseWriter, r *http.Request) error {
	rule, err := s.Store.Rule(r.Context(), r.PathValue("id"))
	if err != nil {
		return toNotFound(err, "rule")
	}
	var in domain.ApprovalRuleInput
	if err := decode(r, &in); err != nil {
		return err
	}
	if err := s.applyRule(&rule, in, r); err != nil {
		return err
	}
	if err := s.Store.UpdateRule(r.Context(), rule); err != nil {
		return err
	}
	writeJSON(w, 200, rule)
	return nil
}

func (s *Server) deleteRule(w http.ResponseWriter, r *http.Request) error {
	if err := s.Store.DeleteRule(r.Context(), r.PathValue("id")); err != nil {
		return toNotFound(err, "rule")
	}
	s.Bus.Publish(events.TypeDeletedChanged, struct{}{})
	w.WriteHeader(204)
	return nil
}

// --- secrets ---

var secretName = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,63}$`)

func (s *Server) listSecrets(w http.ResponseWriter, r *http.Request) error {
	xs, err := s.Store.Secrets(r.Context())
	if err != nil {
		return err
	}
	writeJSON(w, 200, xs)
	return nil
}

func (s *Server) applySecret(x *domain.Secret, in domain.SecretInput, r *http.Request) error {
	if in.Name != nil {
		x.Name = strings.TrimSpace(*in.Name)
	}
	if !secretName.MatchString(x.Name) {
		return invalidErr("a secret name uses UPPER_SNAKE_CASE, for example GITHUB_TOKEN")
	}
	if in.Label != nil {
		x.Label = strings.TrimSpace(*in.Label)
	}
	if x.Label == "" {
		x.Label = x.Name
	}
	if in.Description != nil {
		x.Description = *in.Description
	}
	if in.BotIDs.Set {
		if in.BotIDs.Null {
			x.BotIDs = nil
		} else {
			ids := []string{}
			for _, ref := range in.BotIDs.Value {
				b, err := s.Store.Bot(r.Context(), ref)
				if err != nil {
					return invalidErr("unknown bot " + ref)
				}
				ids = append(ids, b.ID)
			}
			x.BotIDs = ids
		}
	}
	return nil
}

func (s *Server) createSecret(w http.ResponseWriter, r *http.Request) error {
	var in domain.SecretInput
	if err := decode(r, &in); err != nil {
		return err
	}
	if in.Value == nil || *in.Value == "" {
		return invalidErr("the secret needs a value")
	}
	now := domain.Now()
	x := domain.Secret{ID: domain.NewID(), CreatedAt: now, UpdatedAt: now}
	if err := s.applySecret(&x, in, r); err != nil {
		return err
	}
	if err := s.Store.CreateSecret(r.Context(), x, *in.Value); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return errf(409, "conflict", "A secret named "+x.Name+" already exists.", "Edit that secret, or choose another name.")
		}
		return err
	}
	if err := s.chosenBots(r.Context(), x); err != nil {
		return err
	}
	x, err := s.Store.Secret(r.Context(), x.ID)
	if err != nil {
		return err
	}
	writeJSON(w, 201, x)
	return nil
}

func (s *Server) patchSecret(w http.ResponseWriter, r *http.Request) error {
	x, err := s.Store.Secret(r.Context(), r.PathValue("id"))
	if err != nil {
		return toNotFound(err, "secret")
	}
	var in domain.SecretInput
	if err := decode(r, &in); err != nil {
		return err
	}
	before := x.BotIDs
	if err := s.applySecret(&x, in, r); err != nil {
		return err
	}
	if in.Value != nil && *in.Value == "" {
		in.Value = nil
	}
	x.UpdatedAt = domain.Now()
	if err := s.Store.UpdateSecret(r.Context(), x, in.Value); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return errf(409, "conflict", "A secret named "+x.Name+" already exists.", "Choose another name.")
		}
		return err
	}
	if !slices.Equal(before, x.BotIDs) {
		if err := s.chosenBots(r.Context(), x); err != nil {
			return err
		}
	}
	x, err = s.Store.Secret(r.Context(), x.ID)
	if err != nil {
		return err
	}
	writeJSON(w, 200, x)
	return nil
}

func (s *Server) deleteSecret(w http.ResponseWriter, r *http.Request) error {
	x, err := s.Store.Secret(r.Context(), r.PathValue("id"))
	if err != nil {
		return toNotFound(err, "secret")
	}
	if err := s.Trash.DeleteSecret(r.Context(), x.ID); err != nil {
		return err
	}
	w.WriteHeader(204)
	return nil
}

// --- notifications ---

func (s *Server) listNotifications(w http.ResponseWriter, r *http.Request) error {
	ns, err := s.Store.Notifications(r.Context(), 200)
	if err != nil {
		return err
	}
	writeJSON(w, 200, ns)
	return nil
}

func (s *Server) readNotifications(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		IDs []string `json:"ids"`
		All bool     `json:"all"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if err := s.Store.MarkNotificationsRead(r.Context(), in.IDs, in.All); err != nil {
		return err
	}
	w.WriteHeader(204)
	return nil
}
