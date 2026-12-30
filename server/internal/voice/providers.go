package voice

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"acorn/internal/domain"
	"acorn/internal/httpx"
	"acorn/internal/native"
	"acorn/internal/ownserver"
	"acorn/internal/store"
)

type SpeechProvider string

const (
	ByElevenLabs SpeechProvider = domain.ProviderElevenLabs
	ByOpenAI     SpeechProvider = domain.ProviderOpenAI
	ByServer     SpeechProvider = native.VoiceServerID
)

type traits struct {
	title   string
	words   string
	exact   bool
	own     bool
	missing string
	http    *http.Client
}

var providers = map[SpeechProvider]traits{
	ByElevenLabs: {title: "ElevenLabs", words: "ElevenLabs", exact: true, missing: "Voice mode needs an ElevenLabs key."},
	ByOpenAI: {title: "OpenAI", words: "OpenAI", missing: "Voice mode needs an OpenAI key.",
		http: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}},
	ByServer: {title: "Own server", words: "Your speech server", exact: true, own: true, missing: "Voice mode needs the address of your speech server.",
		http: ownserver.Client(0)},
}

func speechProvider(id string) (SpeechProvider, error) {
	p := cmp.Or(SpeechProvider(id), ByElevenLabs)
	if _, ok := providers[p]; !ok {
		return "", httpx.Invalid("Unknown voice provider "+id+".", "Pick one from the list.")
	}
	return p, nil
}

// Models of OpenAI. tts-1 and gpt-4o-mini-tts end on 2027-01-06 and only
// realtime models speak after that (developers.openai.com/api/docs/deprecations,
// read on 2026-12-25).
const (
	openAIHears  = "gpt-live-transcribe"
	openAIWrites = "gpt-transcribe"
	openAISpeaks = "gpt-realtime-2.1-mini"
)

type Provider struct {
	ID    SpeechProvider `json:"id"`
	Name  string         `json:"name"`
	Ready bool           `json:"ready"`
	Exact bool           `json:"exact"`
}

func (s *Service) Providers(ctx context.Context) []Provider {
	var out []Provider
	for _, id := range []SpeechProvider{ByElevenLabs, ByOpenAI, ByServer} {
		_, err := reach(ctx, s.d.Store, id)
		out = append(out, Provider{ID: id, Name: providers[id].title, Ready: err == nil, Exact: providers[id].exact})
	}
	return out
}

const codeNeedsKey = "voice_needs_key"

func reach(ctx context.Context, st *store.Store, id SpeechProvider) (endpoint, error) {
	p, err := st.Provider(ctx, string(id))
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return endpoint{}, err
	}
	key := ""
	if err == nil && p.Enabled {
		if key, err = st.ProviderKey(ctx, string(id)); err != nil {
			return endpoint{}, err
		}
	}
	own := providers[id].own
	if own && (!p.Enabled || p.BaseURL == "") || !own && key == "" {
		return endpoint{}, httpx.Err(409, codeNeedsKey, providers[id].missing, "Add it in Settings › Voice.")
	}
	return endpointOf(id, p.BaseURL, key), nil
}

func missing(ctx context.Context, st *store.Store, set Settings) error {
	for _, id := range []SpeechProvider{set.ListenWith, set.SpeakWith} {
		if _, err := reach(ctx, st, id); err != nil {
			return err
		}
	}
	return nil
}

var openAIVoices = []string{"marin", "cedar", "alloy", "ash", "ballad", "coral", "echo", "sage", "shimmer", "verse"}

func (s *Service) VoicesOf(ctx context.Context, provider string) ([]Voice, error) {
	id, err := speechProvider(provider)
	if err != nil {
		return nil, err
	}
	switch id {
	case ByOpenAI:
		out := []Voice{}
		for _, v := range openAIVoices {
			out = append(out, Voice{ID: v, Name: strings.ToUpper(v[:1]) + v[1:], Category: "premade", Labels: map[string]string{}})
		}
		return out, nil
	case ByServer:
		return s.serverVoices(ctx)
	}
	return s.Voices(ctx)
}

func validVoice(id string) error {
	if id == "" || len(id) > 64 || strings.ContainsAny(id, "/?# ") {
		return httpx.Invalid("That voice id is not valid.", "Pick a voice from the list.")
	}
	return nil
}

func (s Settings) voice() (id, name string) {
	switch s.SpeakWith {
	case ByOpenAI:
		return s.OpenAIVoice, strings.ToUpper(s.OpenAIVoice[:1]) + s.OpenAIVoice[1:]
	case ByServer:
		return s.ServerVoice, s.ServerVoice
	}
	return s.VoiceID, s.VoiceName
}

func (s Settings) withVoice(id, name string) Settings {
	switch s.SpeakWith {
	case ByOpenAI:
		s.OpenAIVoice = id
	case ByServer:
		s.ServerVoice = id
	default:
		s.VoiceID, s.VoiceName = id, name
	}
	return s
}

func (s *Service) withServerDefaults(ctx context.Context, set Settings) (Settings, error) {
	hear, speak := set.ListenWith == ByServer && set.ServerListenModel == "", set.SpeakWith == ByServer && set.ServerSpeakModel == ""
	voice := set.SpeakWith == ByServer && set.ServerVoice == ""
	if !hear && !speak && !voice {
		return set, nil
	}
	e, err := reach(ctx, s.d.Store, ByServer)
	if err != nil {
		return set, err
	}
	if hear || speak {
		m, _, err := e.models(ctx)
		if err != nil {
			return set, err
		}
		if hear {
			set.ServerListenModel = first(m.Listening, "whisper-1")
		}
		if speak {
			set.ServerSpeakModel = first(m.Speaking, "tts-1")
		}
	}
	if voice {
		list, _, err := e.voices(ctx)
		if err != nil {
			return set, err
		}
		if len(list) > 0 {
			set.ServerVoice = list[0].ID
		}
	}
	return set, nil
}

func first(list []string, or string) string {
	if len(list) > 0 {
		return list[0]
	}
	return or
}

var needsVoice = httpx.Err(409, "speech_voice", "Your speech server needs a voice.", "Pick one in Settings › Voice.")

var noVoiceList = httpx.Err(502, "speech_no_voices", "Your speech server has no list of voices.", "Type the name of the voice.")

type SpeechService struct {
	Provider SpeechProvider `json:"provider"`
	BaseURL  string         `json:"baseUrl"`
	APIKey   string         `json:"apiKey"`
	Model    string         `json:"model"`
	Voice    string         `json:"voice,omitempty"`
}

func (s *Service) services(ctx context.Context, set Settings) (hear, speak *SpeechService, err error) {
	if set.ListenWith != ByElevenLabs {
		e, err := reach(ctx, s.d.Store, set.ListenWith)
		if err != nil {
			return nil, nil, err
		}
		hear = &SpeechService{Provider: set.ListenWith, BaseURL: e.base, APIKey: e.key, Model: openAIHears}
		if set.ListenWith == ByServer {
			hear.Model = set.ServerListenModel
		}
	}
	switch set.SpeakWith {
	case ByOpenAI:
		speak = &SpeechService{Provider: ByOpenAI, Model: openAISpeaks, Voice: set.OpenAIVoice}
	case ByServer:
		e, err := reach(ctx, s.d.Store, ByServer)
		if err != nil {
			return nil, nil, err
		}
		if set.ServerVoice == "" {
			return nil, nil, needsVoice
		}
		speak = &SpeechService{Provider: ByServer, BaseURL: e.base, APIKey: e.key, Model: set.ServerSpeakModel, Voice: set.ServerVoice}
	}
	return hear, speak, nil
}

func (s *Service) answering(ctx context.Context, set Settings) error {
	if set.ListenWith != ByServer && set.SpeakWith != ByServer {
		return nil
	}
	e, err := reach(ctx, s.d.Store, ByServer)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	if err = e.check(ctx); err == nil {
		set, err = s.withServerDefaults(ctx, set)
	}
	if err == nil && set.SpeakWith == ByServer && set.ServerVoice == "" {
		err = needsVoice
	}
	var why *httpx.Error
	if errors.As(err, &why) {
		return httpx.Err(409, why.Code, why.Message, why.Hint)
	}
	return err
}
