package api

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"acorn/internal/domain"
	"acorn/internal/store"
)

// OAuthStart is the answer of POST /api/connections/{id}/oauth/start.
type OAuthStart struct {
	// URL is the sign-in page to open in a browser.
	URL string `json:"url"`
	// State names the sign-in (it is also part of URL).
	State string `json:"state"`
	// Callback is "server" when the sign-in comes back to this server, or
	// "loopback" when the app receives it and must call
	// POST /api/connections/oauth/finish.
	Callback string `json:"callback"`
}

// ErrNotConfigured is returned by the default services until the real ones
// (agents, native, gateway packages) are plugged in.
var ErrNotConfigured = errors.New("not configured")

// AgentService manages ACP agents: registry, install, sign-in, models.
// Implemented by internal/agents.
type AgentService interface {
	ListAgents(ctx context.Context) ([]domain.AgentInfo, error)
	InstallAgent(ctx context.Context, agentID string) error
	// UpdateAgent installs the newest version of an installed agent.
	UpdateAgent(ctx context.Context, agentID string) error
	// CheckAgentUpdates looks for new versions now.
	CheckAgentUpdates(ctx context.Context) ([]domain.AgentInfo, error)
	StartLogin(ctx context.Context, agentID, methodID string) (domain.LoginFlow, error)
	LoginFlow(ctx context.Context, flowID string) (domain.LoginFlow, error)
	LoginInput(ctx context.Context, flowID, text string) error
	CancelLogin(ctx context.Context, flowID string) error
	Logout(ctx context.Context, agentID string) error
	// UninstallAgent removes an installed agent's files.
	UninstallAgent(ctx context.Context, agentID string) error
	AgentModels(ctx context.Context, agentID string) ([]domain.ModelInfo, error)
}

// ProviderService manages API-key providers. The default keeps keys in the
// store (sealed) and cannot list models; internal/native replaces it.
type ProviderService interface {
	ListProviders(ctx context.Context) ([]domain.ProviderInfo, error)
	PutProvider(ctx context.Context, id string, in domain.ProviderInput) (domain.ProviderInfo, error)
	DeleteProvider(ctx context.Context, id string) error
	ProviderModels(ctx context.Context, id string) ([]domain.ModelInfo, error)
}

// ConnectionService talks to MCP servers of connections (internal/gateway).
// Connection records themselves are stored by the API.
type ConnectionService interface {
	// TestConnection connects, refreshes the tool list and status, stores
	// them, and returns the connection.
	TestConnection(ctx context.Context, connectionID string) (domain.Connection, error)
	// StartOAuth returns the URL the user opens in a browser. The sign-in
	// comes back to this server's /oauth/callback, or, when the server is
	// not reached over https and the app offers one, to the app's own
	// loopback address (the app then calls FinishOAuth). After a completed
	// sign-in on the server's page the browser is sent to returnURL when it
	// is set (the app link acorn://oauth-done?connection=<id>).
	StartOAuth(ctx context.Context, connectionID, loopback, returnURL string) (OAuthStart, error)
	// FinishOAuth takes the sign-in answer an app received on its loopback
	// address (state, code, iss, or error and error_description) and
	// returns the connection id.
	FinishOAuth(ctx context.Context, answer url.Values) (string, error)
	// OAuthCallback handles GET /oauth/callback (public).
	OAuthCallback(w http.ResponseWriter, r *http.Request)
	// Catalog lists well-known MCP servers.
	Catalog(ctx context.Context) ([]domain.ConnectionTemplate, error)
	// Invalidate stops a running connection after its settings changed or
	// it was deleted; the next use starts it with the current settings.
	Invalidate(connectionID string)
	// Removing is called just before a connection is deleted: it gives back
	// keys the server got for it by itself (T3 Code on this machine).
	Removing(ctx context.Context, connectionID string)
}

// --- defaults ---

type noAgents struct{}

func (noAgents) ListAgents(context.Context) ([]domain.AgentInfo, error) {
	return []domain.AgentInfo{}, nil
}
func (noAgents) InstallAgent(context.Context, string) error { return ErrNotConfigured }
func (noAgents) UpdateAgent(context.Context, string) error  { return ErrNotConfigured }
func (noAgents) CheckAgentUpdates(context.Context) ([]domain.AgentInfo, error) {
	return nil, ErrNotConfigured
}
func (noAgents) StartLogin(context.Context, string, string) (domain.LoginFlow, error) {
	return domain.LoginFlow{}, ErrNotConfigured
}
func (noAgents) LoginFlow(context.Context, string) (domain.LoginFlow, error) {
	return domain.LoginFlow{}, store.ErrNotFound
}
func (noAgents) LoginInput(context.Context, string, string) error { return store.ErrNotFound }
func (noAgents) CancelLogin(context.Context, string) error        { return store.ErrNotFound }
func (noAgents) Logout(context.Context, string) error             { return ErrNotConfigured }
func (noAgents) UninstallAgent(context.Context, string) error     { return ErrNotConfigured }
func (noAgents) AgentModels(context.Context, string) ([]domain.ModelInfo, error) {
	return nil, ErrNotConfigured
}

type noConnections struct{}

func (noConnections) TestConnection(context.Context, string) (domain.Connection, error) {
	return domain.Connection{}, ErrNotConfigured
}
func (noConnections) FinishOAuth(context.Context, url.Values) (string, error) {
	return "", ErrNotConfigured
}
func (noConnections) StartOAuth(context.Context, string, string, string) (OAuthStart, error) {
	return OAuthStart{}, ErrNotConfigured
}
func (noConnections) OAuthCallback(w http.ResponseWriter, r *http.Request) {
	writeErr(w, r, ErrNotConfigured)
}
func (noConnections) Invalidate(string)                {}
func (noConnections) Removing(context.Context, string) {}
func (noConnections) Catalog(context.Context) ([]domain.ConnectionTemplate, error) {
	return defaultCatalog(), nil
}

func defaultCatalog() []domain.ConnectionTemplate {
	npx, gh := "npx", "https://api.githubcopilot.com/mcp/"
	return []domain.ConnectionTemplate{
		{ID: "playwright", Name: "Playwright", Description: "Browse the web with a real browser on the server.",
			Input: domain.ConnectionInput{Name: "Playwright", Transport: "stdio", Command: &npx, Args: []string{"-y", "@playwright/mcp@latest"}},
			Auth:  "none", Secrets: []string{}},
		{ID: "github", Name: "GitHub", Description: "Issues, pull requests and code on GitHub.",
			Input: domain.ConnectionInput{Name: "GitHub", Transport: "http", URL: &gh,
				Headers: []domain.NameValue{{Name: "Authorization", SecretRef: domain.Ptr("GITHUB_TOKEN")}}},
			Auth: "header", Secrets: []string{"GITHUB_TOKEN"}},
	}
}

// StoreProviders is the default ProviderService: keys are sealed in the
// store; models cannot be listed until internal/native is plugged in.
type StoreProviders struct{ Store *store.Store }

var builtinProviders = []struct{ id, name, kind string }{
	{"anthropic", "Anthropic", domain.ProviderAnthropic},
	{"openai", "OpenAI", domain.ProviderOpenAI},
	{"openrouter", "OpenRouter", domain.ProviderOpenRouter},
	{"google", "Google", domain.ProviderGoogle},
	{"elevenlabs", "ElevenLabs", domain.ProviderElevenLabs},
}

func providerInfo(p domain.Provider) domain.ProviderInfo {
	return domain.ProviderInfo{ID: p.ID, Name: p.Name, Kind: p.Kind, Purpose: domain.ProviderPurpose(p.Kind), Configured: len(p.KeySealed) > 0 && p.Enabled,
		BaseURL: domain.StrPtr(p.BaseURL), KeyHint: domain.StrPtr(p.KeyHint), Models: []domain.ModelInfo{}}
}

// ListProviders implements ProviderService.
func (s StoreProviders) ListProviders(ctx context.Context) ([]domain.ProviderInfo, error) {
	stored, err := s.Store.Providers(ctx)
	if err != nil {
		return nil, err
	}
	byID := map[string]domain.Provider{}
	for _, p := range stored {
		byID[p.ID] = p
	}
	var out []domain.ProviderInfo
	for _, b := range builtinProviders {
		if p, ok := byID[b.id]; ok {
			out = append(out, providerInfo(p))
			delete(byID, b.id)
		} else {
			out = append(out, domain.ProviderInfo{ID: b.id, Name: b.name, Kind: b.kind, Purpose: domain.ProviderPurpose(b.kind), Models: []domain.ModelInfo{}})
		}
	}
	for _, p := range stored {
		if _, ok := byID[p.ID]; ok {
			out = append(out, providerInfo(p))
		}
	}
	return out, nil
}

// PutProvider implements ProviderService.
func (s StoreProviders) PutProvider(ctx context.Context, id string, in domain.ProviderInput) (domain.ProviderInfo, error) {
	now := domain.Now()
	p, err := s.Store.Provider(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		p = domain.Provider{ID: id, Name: id, Kind: domain.ProviderOpenAICompatible, Enabled: true, CreatedAt: now}
		for _, b := range builtinProviders {
			if b.id == id {
				p.Name, p.Kind = b.name, b.kind
			}
		}
	} else if err != nil {
		return domain.ProviderInfo{}, err
	}
	if in.Name != nil {
		p.Name = *in.Name
	}
	if in.BaseURL != nil {
		p.BaseURL = strings.TrimSpace(*in.BaseURL)
	}
	if in.Enabled != nil {
		p.Enabled = *in.Enabled
	}
	if p.Kind == domain.ProviderOpenAICompatible && p.BaseURL == "" {
		return domain.ProviderInfo{}, &Error{Status: 400, Code: "base_url_required",
			Message: "A custom provider needs a base URL.", Hint: "Enter the OpenAI-compatible endpoint, for example https://host/v1."}
	}
	p.UpdatedAt = now
	if err := s.Store.PutProvider(ctx, p, in.APIKey); err != nil {
		return domain.ProviderInfo{}, err
	}
	p, err = s.Store.Provider(ctx, id)
	return providerInfo(p), err
}

// DeleteProvider implements ProviderService.
func (s StoreProviders) DeleteProvider(ctx context.Context, id string) error {
	return s.Store.DeleteProvider(ctx, id)
}

// ProviderModels implements ProviderService.
func (s StoreProviders) ProviderModels(ctx context.Context, id string) ([]domain.ModelInfo, error) {
	return nil, ErrNotConfigured
}
