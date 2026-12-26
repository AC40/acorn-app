package native

import (
	"context"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"acorn/internal/deps"
	"acorn/internal/domain"
	"acorn/internal/ownserver"
	"acorn/internal/runtime"
)

// VoiceServerID is the id of the one speech server.
const VoiceServerID = "voice-server"

// byAddress reports whether a provider is set up with a base URL and may
// have no key.
func byAddress(kind string) bool {
	return kind == domain.ProviderOpenAICompatible || kind == domain.ProviderVoiceServer
}

// ProviderRecord is a stored provider configuration. The store keeps the
// key encrypted; this type carries it in clear text in memory only.
type ProviderRecord struct {
	ID        string
	Name      string
	Kind      string
	BaseURL   string
	APIKey    string
	Enabled   bool
	UpdatedAt time.Time
}

// KeyStore persists provider records. The store package implements it.
type KeyStore interface {
	ListProviders(ctx context.Context) ([]ProviderRecord, error)
	// GetProvider returns ok=false when the id is not stored.
	GetProvider(ctx context.Context, id string) (rec ProviderRecord, ok bool, err error)
	PutProvider(ctx context.Context, rec ProviderRecord) error
	DeleteProvider(ctx context.Context, id string) error
}

var builtinProviders = []struct{ id, name, kind string }{
	{domain.ProviderAnthropic, "Anthropic", domain.ProviderAnthropic},
	{domain.ProviderOpenAI, "OpenAI", domain.ProviderOpenAI},
	{domain.ProviderOpenRouter, "OpenRouter", domain.ProviderOpenRouter},
	{domain.ProviderGoogle, "Google Gemini", domain.ProviderGoogle},
	{domain.ProviderElevenLabs, "ElevenLabs", domain.ProviderElevenLabs},
	{VoiceServerID, "Own server", domain.ProviderVoiceServer},
}

func builtin(id string) (name, kind string, ok bool) {
	for _, b := range builtinProviders {
		if b.id == id {
			return b.name, b.kind, true
		}
	}
	return "", "", false
}

var customIDRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,40}$`)

// ServiceOptions configure the provider service.
type ServiceOptions struct {
	HTTPClient    *http.Client
	ClientVersion string
	// CheckVoice asks a provider of speech whether it takes its key. It is the
	// voice package's own request: a key counts as good when calls can use it.
	CheckVoice func(ctx context.Context, rec ProviderRecord) error
	// OnChanged hears of a new key or address.
	OnChanged func(id string)
	// WindowOf is the context window of a model whose provider does not tell
	// it; 0 = not known. Optional.
	WindowOf func(model string) int
	// Runtime is what every session gets next to its provider: prices, limits
	// and the key for searches.
	Runtime RuntimeOptions
}

// modelsTTL is how long model lists are cached.
const modelsTTL = time.Hour

// ProviderService manages API-key providers. Its methods match the
// /api/providers endpoints.
type ProviderService struct {
	store KeyStore
	opts  ServiceOptions

	mu     sync.Mutex
	models map[string]modelCache
	errs   map[string]string
}

type modelCache struct {
	at     time.Time
	models []domain.ModelInfo
}

// NewProviderService makes the service.
func NewProviderService(store KeyStore, opts ServiceOptions) *ProviderService {
	deps.Check("providers", opts, "HTTPClient", "OnChanged", "WindowOf")
	if opts.HTTPClient == nil {
		opts.HTTPClient = &http.Client{Timeout: 15 * time.Minute}
	}
	return &ProviderService{store: store, opts: opts, models: map[string]modelCache{}, errs: map[string]string{}}
}

func keyHint(k string) *string {
	if k == "" {
		return nil
	}
	if len(k) <= 8 {
		// Too short to show any of it safely ("x" would show the whole key).
		s := "…"
		if len(k) > 4 {
			s += k[len(k)-2:]
		}
		return &s
	}
	prefix := k[:3]
	if i := strings.LastIndex(k[:min(len(k), 12)], "-"); i > 0 {
		prefix = k[:i+1]
	}
	s := prefix + "…" + k[len(k)-4:]
	return &s
}

func (s *ProviderService) info(rec ProviderRecord, stored bool) domain.ProviderInfo {
	info := domain.ProviderInfo{ID: rec.ID, Name: rec.Name, Kind: rec.Kind, Purpose: domain.ProviderPurpose(rec.Kind), Configured: stored && rec.APIKey != "" || stored && byAddress(rec.Kind) && rec.BaseURL != "", KeyHint: keyHint(rec.APIKey), Models: []domain.ModelInfo{}}
	if rec.BaseURL != "" {
		b := rec.BaseURL
		info.BaseURL = &b
	}
	s.mu.Lock()
	if c, ok := s.models[rec.ID]; ok {
		info.Models = c.models
	}
	if e := s.errs[rec.ID]; e != "" {
		info.LastError = &e
	}
	s.mu.Unlock()
	return info
}

// List returns the built-in providers (configured or not) and custom ones.
func (s *ProviderService) List(ctx context.Context) ([]domain.ProviderInfo, error) {
	recs, err := s.store.ListProviders(ctx)
	if err != nil {
		return nil, err
	}
	byID := map[string]ProviderRecord{}
	for _, r := range recs {
		byID[r.ID] = r
	}
	var out []domain.ProviderInfo
	for _, b := range builtinProviders {
		if r, ok := byID[b.id]; ok {
			out = append(out, s.info(r, true))
			delete(byID, b.id)
		} else {
			out = append(out, s.info(ProviderRecord{ID: b.id, Name: b.name, Kind: b.kind}, false))
		}
	}
	var custom []domain.ProviderInfo
	for _, r := range byID {
		custom = append(custom, s.info(r, true))
	}
	sort.Slice(custom, func(i, j int) bool { return custom[i].Name < custom[j].Name })
	return append(out, custom...), nil
}

// Get returns one provider.
func (s *ProviderService) Get(ctx context.Context, id string) (domain.ProviderInfo, error) {
	rec, ok, err := s.store.GetProvider(ctx, id)
	if err != nil {
		return domain.ProviderInfo{}, err
	}
	if ok {
		return s.info(rec, true), nil
	}
	if name, kind, b := builtin(id); b {
		return s.info(ProviderRecord{ID: id, Name: name, Kind: kind}, false), nil
	}
	return domain.ProviderInfo{}, &runtime.Problem{Code: "provider_not_found", Message: "There is no provider " + id + ".", Status: 404}
}

// Put creates or updates a provider. Custom ids are OpenAI-compatible and
// need a base URL. The key is checked by listing models; a failure is
// stored as lastError but does not reject the change.
func (s *ProviderService) Put(ctx context.Context, id string, in domain.ProviderInput) (domain.ProviderInfo, error) {
	rec, ok, err := s.store.GetProvider(ctx, id)
	if err != nil {
		return domain.ProviderInfo{}, err
	}
	if !ok {
		if name, kind, b := builtin(id); b {
			rec = ProviderRecord{ID: id, Name: name, Kind: kind, Enabled: true}
		} else {
			if !customIDRe.MatchString(id) {
				return domain.ProviderInfo{}, &runtime.Problem{Code: "invalid_provider_id", Message: "Provider ids use lowercase letters, digits and dashes.", Status: 400}
			}
			rec = ProviderRecord{ID: id, Name: id, Kind: domain.ProviderOpenAICompatible, Enabled: true}
		}
	}
	if in.APIKey != nil {
		rec.APIKey = strings.TrimSpace(*in.APIKey)
	}
	if in.BaseURL != nil {
		rec.BaseURL = strings.TrimRight(strings.TrimSpace(*in.BaseURL), "/")
	}
	if in.Name != nil && strings.TrimSpace(*in.Name) != "" {
		rec.Name = strings.TrimSpace(*in.Name)
	}
	if in.Enabled != nil {
		rec.Enabled = *in.Enabled
	}
	if rec.Kind == domain.ProviderOpenAICompatible && rec.BaseURL == "" {
		return domain.ProviderInfo{}, &runtime.Problem{Code: "base_url_required", Message: "A custom provider needs a base URL.", Hint: "For example https://api.example.com/v1", Status: 400}
	}
	if rec.Kind == domain.ProviderVoiceServer && rec.BaseURL == "" {
		return domain.ProviderInfo{}, &runtime.Problem{Code: "base_url_required", Message: "Your speech server needs an address.", Hint: "For example http://192.168.1.20:8000/v1", Status: 400}
	}
	if rec.BaseURL != "" && !strings.HasPrefix(rec.BaseURL, "http://") && !strings.HasPrefix(rec.BaseURL, "https://") {
		return domain.ProviderInfo{}, &runtime.Problem{Code: "invalid_base_url", Message: "The base URL must start with http:// or https://.", Status: 400}
	}
	if in.BaseURL != nil && rec.BaseURL != "" {
		if err := checkVoiceAddress(&rec); err != nil {
			return domain.ProviderInfo{}, err
		}
	}
	rec.UpdatedAt = time.Now().UTC()
	if err := s.store.PutProvider(ctx, rec); err != nil {
		return domain.ProviderInfo{}, err
	}
	s.mu.Lock()
	delete(s.models, id)
	delete(s.errs, id)
	s.mu.Unlock()
	if rec.APIKey != "" || byAddress(rec.Kind) {
		cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		_, _ = s.askModels(cctx, id)
		cancel()
	}
	info, err := s.Get(ctx, id)
	if err == nil && s.opts.OnChanged != nil {
		s.opts.OnChanged(id)
	}
	return info, err
}

// checkVoiceAddress cleans the address of a provider of speech. ElevenLabs has
// none of its own: calls would not use it.
func checkVoiceAddress(rec *ProviderRecord) error {
	switch rec.Kind {
	case domain.ProviderElevenLabs:
		return &runtime.Problem{Code: "invalid_base_url", Message: "ElevenLabs has no other address.", Hint: "Set up your own speech server instead.", Status: 400}
	case domain.ProviderVoiceServer:
		u, err := ownserver.Clean(rec.BaseURL)
		if err != nil {
			return &runtime.Problem{Code: "invalid_base_url", Message: err.Error(), Status: 400}
		}
		rec.BaseURL = strings.TrimRight(u.String(), "/")
	}
	return nil
}

// Delete removes a provider's configuration.
func (s *ProviderService) Delete(ctx context.Context, id string) error {
	if err := s.store.DeleteProvider(ctx, id); err != nil {
		return err
	}
	s.mu.Lock()
	delete(s.models, id)
	delete(s.errs, id)
	s.mu.Unlock()
	return nil
}

// ProviderFor builds the API client for a stored provider.
func (s *ProviderService) ProviderFor(ctx context.Context, id string) (Provider, ProviderRecord, error) {
	rec, ok, err := s.store.GetProvider(ctx, id)
	if err != nil {
		return nil, rec, err
	}
	if !ok || (rec.APIKey == "" && !byAddress(rec.Kind)) {
		return nil, rec, &runtime.Problem{Code: "provider_not_configured", Message: "The provider " + id + " has no API key.", Hint: "Add the key under Settings › Brains.", Status: 409}
	}
	if !rec.Enabled {
		return nil, rec, &runtime.Problem{Code: "provider_disabled", Message: "The provider " + rec.Name + " is turned off.", Status: 409}
	}
	return NewProvider(rec, s.opts.HTTPClient), rec, nil
}

// NewProvider returns the API client for a record.
func NewProvider(rec ProviderRecord, client *http.Client) Provider {
	if domain.ProviderPurpose(rec.Kind) == domain.PurposeVoice {
		return nil // not a brain
	}
	if rec.Kind == domain.ProviderAnthropic {
		return &Anthropic{BaseURL: rec.BaseURL, APIKey: rec.APIKey, Client: client}
	}
	compat := OpenAICompat{Kind: rec.Kind, BaseURL: rec.BaseURL, APIKey: rec.APIKey, Client: client}
	if rec.Kind == domain.ProviderOpenAI {
		return &OpenAI{OpenAICompat: compat}
	}
	return &compat
}

// Models lists a provider's models (cached for modelsTTL).
func (s *ProviderService) Models(ctx context.Context, id string) ([]domain.ModelInfo, error) {
	s.mu.Lock()
	c, ok := s.models[id]
	s.mu.Unlock()
	if ok && time.Since(c.at) < modelsTTL {
		return c.models, nil
	}
	return s.askModels(ctx, id)
}

// askModels asks the provider for its models, which also checks the key.
func (s *ProviderService) askModels(ctx context.Context, id string) ([]domain.ModelInfo, error) {
	p, rec, err := s.ProviderFor(ctx, id)
	if err != nil {
		return nil, err
	}
	voice := domain.ProviderPurpose(rec.Kind) == domain.PurposeVoice
	var models []domain.ModelInfo
	if voice {
		// No models: checking the key is all there is to do.
		err = s.opts.CheckVoice(ctx, rec)
	} else {
		models, err = p.Models(ctx)
		for i, m := range models {
			if w := s.knownWindow(rec.Kind, m.ID); m.ContextWindow == nil && w > 0 {
				models[i].ContextWindow = &w
			}
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		s.errs[id] = err.Error()
		if voice {
			msg := "The " + id + " key did not work."
			if rec.Kind == domain.ProviderVoiceServer {
				msg = "Your speech server did not work."
			}
			return nil, &runtime.Problem{Code: "provider_error", Message: msg, Hint: err.Error(), Status: 502}
		}
		return nil, &runtime.Problem{Code: "provider_error", Message: "Could not list the models of " + id + ".", Hint: err.Error(), Status: 502}
	}
	delete(s.errs, id)
	if models == nil {
		models = []domain.ModelInfo{}
	}
	s.models[id] = modelCache{at: time.Now(), models: models}
	return models, nil
}

// contextWindow returns the cached window of a model (0 if unknown).
func (s *ProviderService) contextWindow(id, model string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, m := range s.models[id].models {
		if m.ID == model && m.ContextWindow != nil {
			return *m.ContextWindow
		}
	}
	if s.opts.WindowOf != nil {
		return s.opts.WindowOf(model)
	}
	return 0
}

func (s *ProviderService) knownWindow(kind, model string) int {
	if s.opts.WindowOf != nil {
		if w := s.opts.WindowOf(model); w > 0 {
			return w
		}
	}
	return defaultWindow(kind, model)
}

// Factory returns the runtime.Factory for Brain.Kind "api".
func (s *ProviderService) Factory() runtime.Factory { return apiFactory{s} }

type apiFactory struct{ s *ProviderService }

func (f apiFactory) Supports(b runtime.Brain) bool {
	return b.Kind == runtime.BrainAPI && b.Provider != ""
}

func (f apiFactory) New(b runtime.Brain) (runtime.Runtime, error) {
	if !f.Supports(b) {
		return nil, runtime.ErrUnsupported
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	p, rec, err := f.s.ProviderFor(ctx, b.Provider)
	if err != nil {
		return nil, err
	}
	if p == nil {
		return nil, &runtime.Problem{Code: "not_a_brain", Message: rec.Name + " is a voice provider, not a brain.", Hint: "Pick another brain in Bot Settings.", Status: 409}
	}
	opts := f.s.opts.Runtime
	opts.Provider, opts.ProviderKind, opts.ClientVersion = p, rec.Kind, f.s.opts.ClientVersion
	opts.WindowOf = func(model string) int { return f.s.contextWindow(b.Provider, model) }
	return NewRuntime(b, opts), nil
}
