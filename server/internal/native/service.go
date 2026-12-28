package native

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"acorn/internal/deps"
	"acorn/internal/domain"
	"acorn/internal/ownserver"
	"acorn/internal/runtime"
)

const VoiceServerID = "voice-server"

func byAddress(kind string) bool {
	return domain.OwnEndpoint(kind) || kind == domain.ProviderVoiceServer
}

type ProviderRecord struct {
	ID        string
	Name      string
	Kind      string
	BaseURL   string
	Models    []string
	APIKey    string `json:"-"`
	Enabled   bool
	UpdatedAt time.Time
}

func (r ProviderRecord) String() string {
	r.APIKey = domain.Deref(keyHint(r.APIKey))
	type shown ProviderRecord
	return fmt.Sprintf("%+v", shown(r))
}

type KeyStore interface {
	ListProviders(ctx context.Context) ([]ProviderRecord, error)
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

type ServiceOptions struct {
	HTTPClient    *http.Client
	ClientVersion string
	CheckVoice    func(ctx context.Context, rec ProviderRecord) error
	OnChanged     func(id string)
	WindowOf      func(model string) int
	Runtime       RuntimeOptions
}

const modelsTTL = time.Hour

type ProviderService struct {
	store KeyStore
	opts  ServiceOptions

	mu     sync.Mutex
	models map[string]modelCache
	errs   map[string]string
	noList map[string]bool
}

type modelCache struct {
	at     time.Time
	models []domain.ModelInfo
}

func NewProviderService(store KeyStore, opts ServiceOptions) *ProviderService {
	deps.Check("providers", opts, "HTTPClient", "OnChanged", "WindowOf")
	if opts.HTTPClient == nil {
		opts.HTTPClient = &http.Client{Timeout: 15 * time.Minute}
	}
	return &ProviderService{store: store, opts: opts, models: map[string]modelCache{}, errs: map[string]string{}, noList: map[string]bool{}}
}

func keyHint(k string) *string {
	if k == "" {
		return nil
	}
	if len(k) <= 8 {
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
	info := domain.ProviderInfo{ID: rec.ID, Name: rec.Name, Kind: rec.Kind, Purpose: domain.ProviderPurpose(rec.Kind), Configured: stored && rec.APIKey != "" || stored && byAddress(rec.Kind) && rec.BaseURL != "", KeyHint: keyHint(rec.APIKey), Models: []domain.ModelInfo{}, TypedModels: domain.NonNil(rec.Models)}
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
	info.NoModelList = s.noList[rec.ID]
	s.mu.Unlock()
	return info
}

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
	if in.Kind != nil && *in.Kind != rec.Kind {
		if !domain.OwnEndpoint(*in.Kind) || !domain.OwnEndpoint(rec.Kind) {
			return domain.ProviderInfo{}, &runtime.Problem{Code: "invalid_provider_kind", Message: "This provider cannot have the format " + *in.Kind + ".",
				Hint: "An endpoint of your own is " + domain.ProviderOpenAICompatible + " or " + domain.ProviderAnthropicCompatible + ".", Status: 400}
		}
		rec.Kind = *in.Kind
	}
	if in.Models != nil {
		if !domain.OwnEndpoint(rec.Kind) {
			return domain.ProviderInfo{}, &runtime.Problem{Code: "models_not_typed", Message: rec.Name + " lists its models itself.", Hint: "Only an endpoint of your own takes model ids by hand.", Status: 400}
		}
		if rec.Models, err = typedModels(*in.Models); err != nil {
			return domain.ProviderInfo{}, err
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
	if rec.Kind == domain.ProviderAnthropicCompatible && rec.BaseURL == "" {
		return domain.ProviderInfo{}, &runtime.Problem{Code: "base_url_required", Message: "A custom provider needs a base URL.", Hint: "For example https://api.example.com (without /v1/messages)", Status: 400}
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
	s.forget(id)
	if rec.APIKey != "" || byAddress(rec.Kind) {
		cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		_, _ = s.askModels(cctx, id, tryTypedModel)
		cancel()
	}
	info, err := s.Get(ctx, id)
	if err == nil && s.opts.OnChanged != nil {
		s.opts.OnChanged(id)
	}
	return info, err
}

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

func (s *ProviderService) Delete(ctx context.Context, id string) error {
	if err := s.store.DeleteProvider(ctx, id); err != nil {
		return err
	}
	s.forget(id)
	return nil
}

func (s *ProviderService) forget(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.models, id)
	delete(s.errs, id)
	delete(s.noList, id)
}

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

func NewProvider(rec ProviderRecord, client *http.Client) Provider {
	if domain.ProviderPurpose(rec.Kind) == domain.PurposeVoice {
		return nil
	}
	if rec.Kind == domain.ProviderAnthropic || rec.Kind == domain.ProviderAnthropicCompatible {
		return &Anthropic{Kind: rec.Kind, BaseURL: rec.BaseURL, APIKey: rec.APIKey, Client: client}
	}
	compat := OpenAICompat{Kind: rec.Kind, BaseURL: rec.BaseURL, APIKey: rec.APIKey, Client: client}
	if rec.Kind == domain.ProviderOpenAI {
		return &OpenAI{OpenAICompat: compat}
	}
	return &compat
}

func (s *ProviderService) Models(ctx context.Context, id string) ([]domain.ModelInfo, error) {
	s.mu.Lock()
	c, ok := s.models[id]
	s.mu.Unlock()
	if ok && time.Since(c.at) < modelsTTL {
		return c.models, nil
	}
	return s.askModels(ctx, id, trustTypedModels)
}

type typedModelCheck bool

const (
	tryTypedModel    typedModelCheck = true
	trustTypedModels typedModelCheck = false
)

func (s *ProviderService) askModels(ctx context.Context, id string, check typedModelCheck) ([]domain.ModelInfo, error) {
	p, rec, err := s.ProviderFor(ctx, id)
	if err != nil {
		return nil, err
	}
	voice := domain.ProviderPurpose(rec.Kind) == domain.PurposeVoice
	var models []domain.ModelInfo
	var noList, untried bool
	if voice {
		err = s.opts.CheckVoice(ctx, rec)
	} else {
		models, err = p.Models(ctx)
		if noList = domain.OwnEndpoint(rec.Kind) && len(models) == 0 && listIsMissing(err); noList {
			switch {
			case len(rec.Models) == 0:
				err = errNoModels{err}
			case check == tryTypedModel:
				err = tryModel(ctx, p, rec.Models[0])
			default:
				err, untried = nil, true
			}
		}
		if domain.OwnEndpoint(rec.Kind) {
			models = withTyped(models, rec)
		}
		for i, m := range models {
			if w := s.knownWindow(rec.Kind, m.ID); m.ContextWindow == nil && w > 0 {
				models[i].ContextWindow = &w
			}
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.noList[id] = noList
	if err != nil && noList && len(rec.Models) > 0 {
		s.errs[id] = forUser(err)
		s.models[id] = modelCache{at: time.Now(), models: models}
		return models, nil
	}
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
	if !untried {
		delete(s.errs, id)
	}
	if models == nil {
		models = []domain.ModelInfo{}
	}
	s.models[id] = modelCache{at: time.Now(), models: models}
	return models, nil
}

type errNoModels struct{ asked error }

func (e errNoModels) Error() string {
	var api *APIError
	if errors.As(e.asked, &api) {
		return fmt.Sprintf("The endpoint did not list its models (HTTP %d). Check the URL, or type the model ids.", api.Status)
	}
	return "The endpoint listed no models. Check the URL, or type the model ids."
}

func listIsMissing(err error) bool {
	var api *APIError
	var syntax *json.SyntaxError
	var shape *json.UnmarshalTypeError
	switch {
	case err == nil:
		return true
	case errors.As(err, &api):
		return api.Status == http.StatusNotFound || api.Status == http.StatusMethodNotAllowed || api.Status == http.StatusNotImplemented
	}
	return errors.As(err, &syntax) || errors.As(err, &shape) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)
}

func tryModel(ctx context.Context, p Provider, model string) error {
	_, err := p.Chat(ctx, ChatRequest{Model: model, Messages: []Message{userText("Hi")}, MaxTokens: 16, OneShot: true}, nil)
	return err
}

func forUser(err error) string {
	var api *APIError
	if errors.As(err, &api) {
		return api.UserMessage()
	}
	return err.Error()
}

const maxTypedModels = 100

func typedModels(in []string) ([]string, error) {
	out := []string{}
	for _, id := range in {
		id = strings.TrimSpace(id)
		switch {
		case id == "" || slices.Contains(out, id):
			continue
		case len(id) > 200 || strings.ContainsFunc(id, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }):
			return nil, &runtime.Problem{Code: "invalid_model_id", Message: "This is not a model id: " + domain.Truncate(id, 60), Hint: "A model id has no spaces, for example claude-sonnet-5-6.", Status: 400}
		}
		out = append(out, id)
	}
	if len(out) > maxTypedModels {
		return nil, &runtime.Problem{Code: "too_many_models", Message: fmt.Sprintf("At most %d model ids.", maxTypedModels), Status: 400}
	}
	return out, nil
}

func withTyped(listed []domain.ModelInfo, rec ProviderRecord) []domain.ModelInfo {
	for _, id := range rec.Models {
		if !slices.ContainsFunc(listed, func(m domain.ModelInfo) bool { return m.ID == id }) {
			listed = append(listed, domain.ModelInfo{ID: id, Name: id,
				Options: effortOptions(rec.Kind == domain.ProviderAnthropicCompatible && anthropicAdaptive(id))})
		}
	}
	return listed
}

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
