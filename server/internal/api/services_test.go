package api_test

import (
	"context"
	"strings"

	"acorn/internal/api"
	"acorn/internal/domain"
	"acorn/internal/store"
)

// The harness starts no agent, no MCP server and calls no provider. A call
// that a test does not expect goes to the nil interface and fails loudly.

type fakeAgents struct {
	api.AgentService
	list   []domain.AgentInfo
	models func(agentID string) ([]domain.ModelInfo, error)
}

func (f *fakeAgents) List(context.Context) []domain.AgentInfo { return f.list }

func (f *fakeAgents) Models(_ context.Context, id string) ([]domain.ModelInfo, error) {
	return f.models(id)
}

type fakeConnections struct {
	api.ConnectionService
	calls []string
}

func (f *fakeConnections) Invalidate(id string) { f.calls = append(f.calls, "invalidate "+id) }

func (f *fakeConnections) Removing(_ context.Context, id string) {
	f.calls = append(f.calls, "removing "+id)
}

// storeProviders keeps keys like the real service, but asks no provider
// whether the key works.
type storeProviders struct {
	api.ProviderService
	st *store.Store
}

func (p storeProviders) List(ctx context.Context) ([]domain.ProviderInfo, error) {
	ps, err := p.st.Providers(ctx)
	out := []domain.ProviderInfo{}
	for _, x := range ps {
		out = append(out, domain.ProviderInfo{ID: x.ID, Name: x.Name, Kind: x.Kind, Purpose: domain.ProviderPurpose(x.Kind),
			Configured: len(x.KeySealed) > 0 || x.Kind == domain.ProviderVoiceServer && x.BaseURL != "", BaseURL: domain.StrPtr(x.BaseURL),
			KeyHint: domain.StrPtr(x.KeyHint), Models: []domain.ModelInfo{{ID: "m"}}})
	}
	return out, err
}

func (p storeProviders) Put(ctx context.Context, id string, in domain.ProviderInput) (domain.ProviderInfo, error) {
	x, err := p.st.Provider(ctx, id)
	if err != nil {
		// The built-in providers have their id as their kind.
		x = domain.Provider{ID: id, Name: id, Kind: strings.ReplaceAll(id, "-", "_"), Enabled: true}
	}
	if in.BaseURL != nil {
		x.BaseURL = *in.BaseURL
	}
	if err := p.st.PutProvider(ctx, x, in.APIKey); err != nil {
		return domain.ProviderInfo{}, err
	}
	return domain.ProviderInfo{ID: id, Kind: x.Kind, Purpose: domain.ProviderPurpose(x.Kind), Configured: true}, nil
}

func (p storeProviders) Delete(ctx context.Context, id string) error {
	return p.st.DeleteProvider(ctx, id)
}
