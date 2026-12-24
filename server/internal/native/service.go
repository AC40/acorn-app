package native

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"acorn/internal/acp"
	"acorn/internal/runtime"
)

// Provider kinds.
const (
	KindAnthropic        = "anthropic"
	KindOpenAI           = "openai"
	KindOpenRouter       = "openrouter"
	KindGoogle           = "google"
	KindOpenAICompatible = "openai_compatible"
	// KindElevenLabs is a voice provider (speech in and out for voice
	// mode), not a brain: it has no models and never shows in the picker.
	KindElevenLabs = "elevenlabs"
)

// Provider purposes (ProviderInfo.Purpose).
const (
	PurposeBrain = "brain"
	PurposeVoice = "voice"
)

// IsVoiceKind reports whether a provider kind is for voice, not a brain.
func IsVoiceKind(kind string) bool { return kind == KindElevenLabs }

// PurposeOf is "voice" for voice providers and "brain" for the rest.
func PurposeOf(kind string) string {
	if IsVoiceKind(kind) {
		return PurposeVoice
	}
	return PurposeBrain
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

// ProviderInput is the body of PUT /api/providers/{id}.
type ProviderInput struct {
	APIKey  *string `json:"apiKey,omitempty"`
	BaseURL *string `json:"baseUrl,omitempty"`
	Name    *string `json:"name,omitempty"`
	Enabled *bool   `json:"enabled,omitempty"`
}

// ProviderInfo mirrors the protocol type ProviderInfo.
type ProviderInfo struct {
	ID         string          `json:"id"`
	Name       string          `json:"name"`
	Kind       string          `json:"kind"`
	Purpose    string          `json:"purpose"`
	Configured bool            `json:"configured"`
	Enabled    bool            `json:"enabled"`
	BaseURL    *string         `json:"baseUrl"`
	KeyHint    *string         `json:"keyHint"`
	Models     []acp.ModelInfo `json:"models"`
	LastError  *string         `json:"lastError"`
}

// Error is a service error with a code and texts for people.
type Error struct {
	Code    string
	Message string
	Hint    string
	Status  int
}

func (e *Error) Error() string {
	if e.Hint != "" {
		return e.Message + " " + e.Hint
	}
	return e.Message
}

// UserCode, UserMessage and UserHint implement runtime.UserError.
func (e *Error) UserCode() string    { return e.Code }
func (e *Error) UserMessage() string { return e.Message }
func (e *Error) UserHint() string    { return e.Hint }

var builtinProviders = []struct{ id, name, kind string }{
	{KindAnthropic, "Anthropic", KindAnthropic},
	{KindOpenAI, "OpenAI", KindOpenAI},
	{KindOpenRouter, "OpenRouter", KindOpenRouter},
	{KindGoogle, "Google Gemini", KindGoogle},
	{KindElevenLabs, "ElevenLabs", KindElevenLabs},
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
	// ModelsTTL is how long model lists are cached (default 1 h).
	ModelsTTL time.Duration
	// Runtime defaults for new sessions.
	Runtime RuntimeOptions
}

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
	models []acp.ModelInfo
}

// NewProviderService makes the service.
func NewProviderService(store KeyStore, opts ServiceOptions) *ProviderService {
	if opts.HTTPClient == nil {
		opts.HTTPClient = &http.Client{Timeout: 15 * time.Minute}
	}
	if opts.ModelsTTL == 0 {
		opts.ModelsTTL = time.Hour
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

func (s *ProviderService) info(rec ProviderRecord, stored bool) ProviderInfo {
	info := ProviderInfo{ID: rec.ID, Name: rec.Name, Kind: rec.Kind, Purpose: PurposeOf(rec.Kind), Configured: stored && rec.APIKey != "" || stored && rec.Kind == KindOpenAICompatible && rec.BaseURL != "", Enabled: rec.Enabled || !stored, KeyHint: keyHint(rec.APIKey), Models: []acp.ModelInfo{}}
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
func (s *ProviderService) List(ctx context.Context) ([]ProviderInfo, error) {
	recs, err := s.store.ListProviders(ctx)
	if err != nil {
		return nil, err
	}
	byID := map[string]ProviderRecord{}
	for _, r := range recs {
		byID[r.ID] = r
	}
	var out []ProviderInfo
	for _, b := range builtinProviders {
		if r, ok := byID[b.id]; ok {
			out = append(out, s.info(r, true))
			delete(byID, b.id)
		} else {
			out = append(out, s.info(ProviderRecord{ID: b.id, Name: b.name, Kind: b.kind}, false))
		}
	}
	var custom []ProviderInfo
	for _, r := range byID {
		custom = append(custom, s.info(r, true))
	}
	sort.Slice(custom, func(i, j int) bool { return custom[i].Name < custom[j].Name })
	return append(out, custom...), nil
}

// Get returns one provider.
func (s *ProviderService) Get(ctx context.Context, id string) (ProviderInfo, error) {
	rec, ok, err := s.store.GetProvider(ctx, id)
	if err != nil {
		return ProviderInfo{}, err
	}
	if ok {
		return s.info(rec, true), nil
	}
	if name, kind, b := builtin(id); b {
		return s.info(ProviderRecord{ID: id, Name: name, Kind: kind}, false), nil
	}
	return ProviderInfo{}, &Error{Code: "provider_not_found", Message: "There is no provider " + id + ".", Status: 404}
}

// Put creates or updates a provider. Custom ids are OpenAI-compatible and
// need a base URL. The key is checked by listing models; a failure is
// stored as lastError but does not reject the change.
func (s *ProviderService) Put(ctx context.Context, id string, in ProviderInput) (ProviderInfo, error) {
	rec, ok, err := s.store.GetProvider(ctx, id)
	if err != nil {
		return ProviderInfo{}, err
	}
	if !ok {
		if name, kind, b := builtin(id); b {
			rec = ProviderRecord{ID: id, Name: name, Kind: kind, Enabled: true}
		} else {
			if !customIDRe.MatchString(id) {
				return ProviderInfo{}, &Error{Code: "invalid_provider_id", Message: "Provider ids use lowercase letters, digits and dashes.", Status: 400}
			}
			rec = ProviderRecord{ID: id, Name: id, Kind: KindOpenAICompatible, Enabled: true}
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
	if rec.Kind == KindOpenAICompatible && rec.BaseURL == "" {
		return ProviderInfo{}, &Error{Code: "base_url_required", Message: "A custom provider needs a base URL.", Hint: "For example https://api.example.com/v1", Status: 400}
	}
	if rec.BaseURL != "" && !strings.HasPrefix(rec.BaseURL, "http://") && !strings.HasPrefix(rec.BaseURL, "https://") {
		return ProviderInfo{}, &Error{Code: "invalid_base_url", Message: "The base URL must start with http:// or https://.", Status: 400}
	}
	rec.UpdatedAt = time.Now().UTC()
	if err := s.store.PutProvider(ctx, rec); err != nil {
		return ProviderInfo{}, err
	}
	s.mu.Lock()
	delete(s.models, id)
	delete(s.errs, id)
	s.mu.Unlock()
	if rec.APIKey != "" || rec.Kind == KindOpenAICompatible {
		cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		_, _ = s.Models(cctx, id, true)
		cancel()
	}
	return s.Get(ctx, id)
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
	if !ok || (rec.APIKey == "" && rec.Kind != KindOpenAICompatible) {
		return nil, rec, &Error{Code: "provider_not_configured", Message: "The provider " + id + " has no API key.", Hint: "Add the key under Settings → Agents and keys.", Status: 409}
	}
	if !rec.Enabled {
		return nil, rec, &Error{Code: "provider_disabled", Message: "The provider " + rec.Name + " is turned off.", Status: 409}
	}
	return NewProvider(rec, s.opts.HTTPClient), rec, nil
}

// NewProvider returns the API client for a record.
func NewProvider(rec ProviderRecord, client *http.Client) Provider {
	if IsVoiceKind(rec.Kind) {
		return nil // not a brain
	}
	if rec.Kind == KindAnthropic {
		return &Anthropic{BaseURL: rec.BaseURL, APIKey: rec.APIKey, Client: client}
	}
	return &OpenAICompat{Kind: rec.Kind, BaseURL: rec.BaseURL, APIKey: rec.APIKey, Client: client}
}

// Models lists a provider's models (cached for ModelsTTL).
func (s *ProviderService) Models(ctx context.Context, id string, refresh bool) ([]acp.ModelInfo, error) {
	s.mu.Lock()
	c, ok := s.models[id]
	s.mu.Unlock()
	if ok && !refresh && time.Since(c.at) < s.opts.ModelsTTL {
		return c.models, nil
	}
	p, rec, err := s.ProviderFor(ctx, id)
	if err != nil {
		return nil, err
	}
	var models []acp.ModelInfo
	if IsVoiceKind(rec.Kind) {
		// No models: checking the key is all there is to do.
		err = CheckVoiceKey(ctx, s.opts.HTTPClient, rec)
	} else {
		models, err = p.Models(ctx)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		s.errs[id] = err.Error()
		if IsVoiceKind(rec.Kind) {
			return nil, &Error{Code: "provider_error", Message: "The " + id + " key did not work.", Hint: err.Error(), Status: 502}
		}
		return nil, &Error{Code: "provider_error", Message: "Could not list the models of " + id + ".", Hint: err.Error(), Status: 502}
	}
	delete(s.errs, id)
	if models == nil {
		models = []acp.ModelInfo{}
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
	return 0
}

// Factory returns the runtime.Factory for Brain.Kind "api".
func (s *ProviderService) Factory() runtime.Factory { return apiFactory{s} }

type apiFactory struct{ s *ProviderService }

func (f apiFactory) Supports(b runtime.Brain) bool { return b.Kind == "api" && b.Provider != "" }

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
		return nil, &Error{Code: "not_a_brain", Message: rec.Name + " is a voice provider, not a brain.", Hint: "Pick another brain in Bot Settings.", Status: 409}
	}
	opts := f.s.opts.Runtime
	opts.Provider = p
	opts.ProviderKind = rec.Kind
	opts.ClientVersion = f.s.opts.ClientVersion
	if opts.HTTPClient == nil {
		opts.HTTPClient = &http.Client{Timeout: time.Minute}
	}
	if opts.ContextWindow == 0 {
		opts.ContextWindow = f.s.contextWindow(b.Provider, b.Model)
		opts.WindowOf = func(model string) int { return f.s.contextWindow(b.Provider, model) }
	}
	return NewRuntime(b, opts), nil
}

// MemoryKeyStore is an in-memory KeyStore for tests and development.
type MemoryKeyStore struct {
	mu   sync.Mutex
	recs map[string]ProviderRecord
}

func (m *MemoryKeyStore) ListProviders(ctx context.Context) ([]ProviderRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []ProviderRecord
	for _, r := range m.recs {
		out = append(out, r)
	}
	return out, nil
}

func (m *MemoryKeyStore) GetProvider(ctx context.Context, id string) (ProviderRecord, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.recs[id]
	return r, ok, nil
}

func (m *MemoryKeyStore) PutProvider(ctx context.Context, rec ProviderRecord) error {
	if rec.ID == "" {
		return errors.New("empty id")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.recs == nil {
		m.recs = map[string]ProviderRecord{}
	}
	m.recs[rec.ID] = rec
	return nil
}

func (m *MemoryKeyStore) DeleteProvider(ctx context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.recs, id)
	return nil
}
