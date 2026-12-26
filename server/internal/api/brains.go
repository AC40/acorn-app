package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"time"

	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/httpx"
	"acorn/internal/runtime"
	"acorn/internal/store"
)

func (s *Server) brainRoutes() {
	s.device("GET /api/agents", s.listAgents)
	s.device("POST /api/agents/{id}/install", s.installAgent)
	s.device("POST /api/agents/{id}/update", s.updateAgent)
	s.device("POST /api/agents/check-updates", s.checkAgentUpdates)
	s.device("GET /api/agent-settings", s.getAgentSettings)
	s.device("PUT /api/agent-settings", s.putAgentSettings)
	s.device("POST /api/agents/{id}/login", s.startLogin)
	s.device("POST /api/agents/{id}/logout", s.logout)
	s.device("DELETE /api/agents/{id}", s.uninstallAgent)
	s.device("GET /api/agents/{id}/models", s.agentModels)
	s.device("GET /api/login-flows/{id}", s.getLoginFlow)
	s.device("POST /api/login-flows/{id}/input", s.loginInput)
	s.device("DELETE /api/login-flows/{id}", s.cancelLogin)
	s.device("GET /api/providers", s.listProviders)
	s.device("PUT /api/providers/{id}", s.putProvider)
	s.device("DELETE /api/providers/{id}", s.deleteProvider)
	s.device("GET /api/providers/{id}/models", s.providerModels)
	s.device("GET /api/brains", s.brains)
	s.device("PUT /api/favorite-models", s.putFavoriteModel)
}

func (s *Server) listAgents(w http.ResponseWriter, r *http.Request) error {
	httpx.Write(w, 200, domain.NonNil(s.Agents.List(r.Context())))
	return nil
}

func (s *Server) installAgent(w http.ResponseWriter, r *http.Request) error {
	if err := s.Agents.Install(r.Context(), r.PathValue("id")); err != nil {
		return err
	}
	httpx.Write(w, 202, map[string]bool{"started": true})
	return nil
}

func (s *Server) updateAgent(w http.ResponseWriter, r *http.Request) error {
	if err := s.Agents.Update(r.Context(), r.PathValue("id")); err != nil {
		return err
	}
	httpx.Write(w, 202, map[string]bool{"started": true})
	return nil
}

func (s *Server) checkAgentUpdates(w http.ResponseWriter, r *http.Request) error {
	as, err := s.Agents.CheckUpdates(r.Context())
	if err != nil {
		return err
	}
	httpx.Write(w, 200, domain.NonNil(as))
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
	httpx.Write(w, 200, AgentSettings(r.Context(), s.Store))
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
	httpx.Write(w, 200, in)
	return nil
}

func (s *Server) startLogin(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		MethodID string `json:"methodId"`
	}
	if err := decodeOptional(r, &in); err != nil {
		return err
	}
	f, err := s.Agents.StartLogin(r.Context(), r.PathValue("id"), in.MethodID)
	if err != nil {
		return err
	}
	s.Bus.Publish(events.TypeLoginUpdated, f)
	httpx.Write(w, 200, f)
	return nil
}

func (s *Server) getLoginFlow(w http.ResponseWriter, r *http.Request) error {
	f, err := s.Agents.Login(r.PathValue("id"))
	if err != nil {
		return toNotFound(err, "sign-in")
	}
	httpx.Write(w, 200, f)
	return nil
}

func (s *Server) loginInput(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Text string `json:"text"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if err := s.Agents.LoginInput(r.PathValue("id"), in.Text); err != nil {
		return toNotFound(err, "sign-in")
	}
	w.WriteHeader(204)
	return nil
}

func (s *Server) cancelLogin(w http.ResponseWriter, r *http.Request) error {
	if err := s.Agents.CancelLogin(r.PathValue("id")); err != nil {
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
	users, err := s.brainUsers(r.Context(), func(b domain.Brain) bool { return b.Kind == runtime.BrainACP && b.AgentID == id })
	if err != nil {
		return err
	}
	if len(users) > 0 {
		return httpx.Err(409, "agent_in_use", "A bot still runs on this agent: "+strings.Join(users, ", ")+".",
			"Give those bots another brain in Bot Settings first, then remove the agent.")
	}
	if err := s.Agents.Uninstall(r.Context(), id); err != nil {
		return err
	}
	w.WriteHeader(204)
	return nil
}

// brainUsers are the names of the bots that run on a brain.
func (s *Server) brainUsers(ctx context.Context, on func(domain.Brain) bool) ([]string, error) {
	bots, err := s.Store.Bots(ctx)
	var users []string
	for _, b := range bots {
		if on(b.Brain) {
			users = append(users, b.Name)
		}
	}
	return users, err
}

func (s *Server) agentModels(w http.ResponseWriter, r *http.Request) error {
	ms, err := s.Agents.Models(r.Context(), r.PathValue("id"))
	if err != nil {
		return err
	}
	httpx.Write(w, 200, domain.NonNil(ms))
	return nil
}

func (s *Server) listProviders(w http.ResponseWriter, r *http.Request) error {
	ps, err := s.Providers.List(r.Context())
	if err != nil {
		return err
	}
	httpx.Write(w, 200, domain.NonNil(ps))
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
	p, err := s.Providers.Put(r.Context(), id, in)
	if err != nil {
		return err
	}
	httpx.Write(w, 200, p)
	return nil
}

func (s *Server) deleteProvider(w http.ResponseWriter, r *http.Request) error {
	id := r.PathValue("id")
	users, err := s.brainUsers(r.Context(), func(b domain.Brain) bool { return b.Kind == runtime.BrainAPI && b.Provider == id })
	if err != nil {
		return err
	}
	if len(users) > 0 {
		return httpx.Err(409, "provider_in_use", "A bot still runs on this provider: "+strings.Join(users, ", ")+".",
			"Give those bots another brain in Bot Settings first, then remove it.")
	}
	if err := s.Providers.Delete(r.Context(), id); err != nil {
		return toNotFound(err, "provider")
	}
	w.WriteHeader(204)
	return nil
}

func (s *Server) providerModels(w http.ResponseWriter, r *http.Request) error {
	ms, err := s.Providers.Models(r.Context(), r.PathValue("id"))
	if err != nil {
		return err
	}
	httpx.Write(w, 200, domain.NonNil(ms))
	return nil
}

// brains returns only ready agents and configured providers. It does not wait
// for an agent that has not told its models yet: that can take a minute, and
// the event agent.updated brings them.
func (s *Server) brains(w http.ResponseWriter, r *http.Request) error {
	ps, err := s.Providers.List(r.Context())
	if err != nil {
		return err
	}
	out := domain.BrainsResponse{Agents: []domain.AgentInfo{}, Providers: []domain.ProviderInfo{}, Favorites: s.favoriteModels(r.Context())}
	for _, p := range ps {
		if p.Configured && domain.ProviderPurpose(p.Kind) == domain.PurposeBrain {
			out.Providers = append(out.Providers, p)
		}
	}
	// No event tells about the models of a provider, so these are worth a
	// wait; one that does not answer holds up the others no longer than this.
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	for i := range out.Providers {
		p := &out.Providers[i]
		wg.Go(func() {
			if len(p.Models) == 0 {
				p.Models, _ = s.Providers.Models(ctx, p.ID)
			}
			p.Models = domain.NonNil(p.Models)
		})
	}
	wg.Wait()
	// The agents come last: what agent.updated told the apps during the wait
	// must not be taken back by an older list.
	for _, a := range s.Agents.List(r.Context()) {
		if !a.Ready {
			continue
		}
		if len(a.Models) == 0 {
			s.askForModels(a.ID)
		}
		a.Models = domain.NonNil(a.Models)
		out.Agents = append(out.Agents, a)
	}
	if !mayAll(r) {
		withoutSetup(&out)
	}
	httpx.Write(w, 200, out)
	return nil
}

// askForModels has an agent tell its models in the background, at most once
// in ten minutes: an agent that has none to tell is not started on every look
// at the picker.
func (s *Server) askForModels(agentID string) {
	s.askedMu.Lock()
	defer s.askedMu.Unlock()
	if time.Since(s.asked[agentID]) < 10*time.Minute {
		return
	}
	s.asked[agentID] = time.Now()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		if _, err := s.Agents.Models(ctx, agentID); err != nil {
			s.Log.Info("api: an agent did not tell its models", "agent", agentID, "err", err)
		}
	}()
}

// AgentService manages ACP agents: registry, install, sign-in, models. It is
// an agents.Service; the tests of the API have their own.
type AgentService interface {
	List(ctx context.Context) []domain.AgentInfo
	Install(ctx context.Context, agentID string) error
	Update(ctx context.Context, agentID string) error
	CheckUpdates(ctx context.Context) ([]domain.AgentInfo, error)
	StartLogin(ctx context.Context, agentID, methodID string) (domain.LoginFlow, error)
	Login(flowID string) (domain.LoginFlow, error)
	LoginInput(flowID, text string) error
	CancelLogin(flowID string) error
	Logout(ctx context.Context, agentID string) error
	Uninstall(ctx context.Context, agentID string) error
	Models(ctx context.Context, agentID string) ([]domain.ModelInfo, error)
}

// ProviderService manages API-key providers. It is a native.ProviderService;
// the tests of the API have their own.
type ProviderService interface {
	List(ctx context.Context) ([]domain.ProviderInfo, error)
	Put(ctx context.Context, id string, in domain.ProviderInput) (domain.ProviderInfo, error)
	Delete(ctx context.Context, id string) error
	Models(ctx context.Context, id string) ([]domain.ModelInfo, error)
}
