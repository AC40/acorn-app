package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/store"
)

func (s *Server) listAgents(w http.ResponseWriter, r *http.Request) error {
	as, err := s.Agents.ListAgents(r.Context())
	if err != nil {
		return err
	}
	writeJSON(w, 200, domain.NonNil(as))
	return nil
}

func (s *Server) installAgent(w http.ResponseWriter, r *http.Request) error {
	if err := s.Agents.InstallAgent(r.Context(), r.PathValue("id")); err != nil {
		return err
	}
	writeJSON(w, 202, map[string]bool{"started": true})
	return nil
}

func (s *Server) updateAgent(w http.ResponseWriter, r *http.Request) error {
	if err := s.Agents.UpdateAgent(r.Context(), r.PathValue("id")); err != nil {
		return err
	}
	writeJSON(w, 202, map[string]bool{"started": true})
	return nil
}

func (s *Server) checkAgentUpdates(w http.ResponseWriter, r *http.Request) error {
	as, err := s.Agents.CheckAgentUpdates(r.Context())
	if err != nil {
		return err
	}
	writeJSON(w, 200, domain.NonNil(as))
	return nil
}

const agentSettingsKey = "agent_settings"

// AgentSettings are the stored settings for all agents.
func AgentSettings(ctx context.Context, st *store.Store) domain.AgentSettings {
	var v domain.AgentSettings
	if raw, err := st.Setting(ctx, agentSettingsKey); err == nil && raw != "" {
		_ = json.Unmarshal([]byte(raw), &v)
	}
	return v
}

func (s *Server) getAgentSettings(w http.ResponseWriter, r *http.Request) error {
	writeJSON(w, 200, AgentSettings(r.Context(), s.Store))
	return nil
}

func (s *Server) putAgentSettings(w http.ResponseWriter, r *http.Request) error {
	var in domain.AgentSettings
	if err := decode(r, &in); err != nil {
		return err
	}
	if err := s.Store.SetSetting(r.Context(), agentSettingsKey, string(domain.MustJSON(in))); err != nil {
		return err
	}
	writeJSON(w, 200, in)
	return nil
}

func (s *Server) startLogin(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		MethodID string `json:"methodId"`
	}
	if r.ContentLength != 0 {
		if err := decode(r, &in); err != nil {
			return err
		}
	}
	f, err := s.Agents.StartLogin(r.Context(), r.PathValue("id"), in.MethodID)
	if err != nil {
		return err
	}
	s.Bus.Publish(events.TypeLoginUpdated, f)
	writeJSON(w, 200, f)
	return nil
}

func (s *Server) getLoginFlow(w http.ResponseWriter, r *http.Request) error {
	f, err := s.Agents.LoginFlow(r.Context(), r.PathValue("id"))
	if err != nil {
		return toNotFound(err, "sign-in")
	}
	writeJSON(w, 200, f)
	return nil
}

func (s *Server) loginInput(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Text string `json:"text"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if err := s.Agents.LoginInput(r.Context(), r.PathValue("id"), in.Text); err != nil {
		return toNotFound(err, "sign-in")
	}
	w.WriteHeader(204)
	return nil
}

func (s *Server) cancelLogin(w http.ResponseWriter, r *http.Request) error {
	if err := s.Agents.CancelLogin(r.Context(), r.PathValue("id")); err != nil {
		return toNotFound(err, "sign-in")
	}
	w.WriteHeader(204)
	return nil
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) error {
	if err := s.Agents.Logout(r.Context(), r.PathValue("id")); err != nil {
		return err
	}
	w.WriteHeader(204)
	return nil
}

// uninstallAgent removes an installed agent. It is refused while a bot
// runs on it: change those bots' brain first.
func (s *Server) uninstallAgent(w http.ResponseWriter, r *http.Request) error {
	id := r.PathValue("id")
	bots, err := s.Store.Bots(r.Context())
	if err != nil {
		return err
	}
	var users []string
	for _, b := range bots {
		if b.Brain.Kind == "acp" && b.Brain.AgentID == id {
			users = append(users, b.Name)
		}
	}
	if len(users) > 0 {
		return errf(409, "agent_in_use", "A bot still runs on this agent: "+strings.Join(users, ", ")+".",
			"Give those bots another brain in Bot Settings first, then remove the agent.")
	}
	if err := s.Agents.UninstallAgent(r.Context(), id); err != nil {
		return err
	}
	w.WriteHeader(204)
	return nil
}

// providerUsers are the names of the bots that run on an API provider.
func (s *Server) providerUsers(r *http.Request, id string) ([]string, error) {
	bots, err := s.Store.Bots(r.Context())
	if err != nil {
		return nil, err
	}
	var users []string
	for _, b := range bots {
		if b.Brain.Kind == "api" && b.Brain.Provider == id {
			users = append(users, b.Name)
		}
	}
	return users, nil
}

func (s *Server) agentModels(w http.ResponseWriter, r *http.Request) error {
	ms, err := s.Agents.AgentModels(r.Context(), r.PathValue("id"))
	if err != nil {
		return err
	}
	writeJSON(w, 200, domain.NonNil(ms))
	return nil
}

func (s *Server) listProviders(w http.ResponseWriter, r *http.Request) error {
	ps, err := s.Providers.ListProviders(r.Context())
	if err != nil {
		return err
	}
	writeJSON(w, 200, domain.NonNil(ps))
	return nil
}

func (s *Server) putProvider(w http.ResponseWriter, r *http.Request) error {
	var in domain.ProviderInput
	if err := decode(r, &in); err != nil {
		return err
	}
	id := strings.ToLower(strings.TrimSpace(r.PathValue("id")))
	if id == "" || strings.ContainsAny(id, " /") {
		return invalidErr("the provider id may not contain spaces or slashes")
	}
	p, err := s.Providers.PutProvider(r.Context(), id, in)
	if err != nil {
		return err
	}
	writeJSON(w, 200, p)
	return nil
}

func (s *Server) deleteProvider(w http.ResponseWriter, r *http.Request) error {
	users, err := s.providerUsers(r, r.PathValue("id"))
	if err != nil {
		return err
	}
	if len(users) > 0 {
		return errf(409, "provider_in_use", "A bot still runs on this provider: "+strings.Join(users, ", ")+".",
			"Give those bots another brain in Bot Settings first, then remove it.")
	}
	if err := s.Providers.DeleteProvider(r.Context(), r.PathValue("id")); err != nil {
		return toNotFound(err, "provider")
	}
	w.WriteHeader(204)
	return nil
}

func (s *Server) providerModels(w http.ResponseWriter, r *http.Request) error {
	ms, err := s.Providers.ProviderModels(r.Context(), r.PathValue("id"))
	if err != nil {
		return err
	}
	writeJSON(w, 200, domain.NonNil(ms))
	return nil
}

// brains returns only ready agents and configured providers.
func (s *Server) brains(w http.ResponseWriter, r *http.Request) error {
	as, err := s.Agents.ListAgents(r.Context())
	if err != nil {
		return err
	}
	ps, err := s.Providers.ListProviders(r.Context())
	if err != nil {
		return err
	}
	out := domain.BrainsResponse{Agents: []domain.AgentInfo{}, Providers: []domain.ProviderInfo{}, Favorites: s.favoriteModels(r.Context())}
	ctx := r.Context()
	for _, a := range as {
		if !a.Ready {
			continue
		}
		if len(a.Models) == 0 {
			// The picker needs models: probe once (cached afterwards).
			mctx, cancel := context.WithTimeout(ctx, 45*time.Second)
			if ms, err := s.Agents.AgentModels(mctx, a.ID); err == nil {
				a.Models = ms
			}
			cancel()
		}
		a.Models = domain.NonNil(a.Models)
		out.Agents = append(out.Agents, a)
	}
	for _, p := range ps {
		if !p.Configured || domain.ProviderPurpose(p.Kind) != "brain" {
			continue
		}
		if len(p.Models) == 0 {
			mctx, cancel := context.WithTimeout(ctx, 20*time.Second)
			if ms, err := s.Providers.ProviderModels(mctx, p.ID); err == nil {
				p.Models = ms
			}
			cancel()
		}
		p.Models = domain.NonNil(p.Models)
		out.Providers = append(out.Providers, p)
	}
	writeJSON(w, 200, out)
	return nil
}
