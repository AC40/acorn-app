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

// Who turns speech into text and text into speech. ElevenLabs is the
// default. The others are OpenAI, with the key the user may already have for
// a brain, and a server of the user that speaks OpenAI's audio API
// (Speaches, Kokoro-FastAPI and others). Hearing and speaking are chosen
// apart. Meetings stay with ElevenLabs: they need to know who spoke.

// SpeechProvider is who hears or speaks. It is the id of a provider in the
// store, too.
type SpeechProvider string

const (
	ByElevenLabs SpeechProvider = domain.ProviderElevenLabs
	ByOpenAI     SpeechProvider = domain.ProviderOpenAI
	ByServer     SpeechProvider = native.VoiceServerID
)

// traits is what a speech provider is and can do.
type traits struct {
	title string // for the apps
	words string // in messages
	// exact: it speaks the text word for word. One that may change words
	// cannot read out a request that is answered by voice.
	exact bool
	// own: a server of the user. It has an address, may have no key, and
	// costs nothing.
	own     bool
	missing string // what the user hears when it is not set up
	// http reaches it. A redirect is not followed: it would carry the user's
	// words to a place nobody chose. There is no limit of time on the client,
	// because a long recording needs longer than a sentence (endpoint.do).
	http *http.Client
}

var providers = map[SpeechProvider]traits{
	ByElevenLabs: {title: "ElevenLabs", words: "ElevenLabs", exact: true, missing: "Voice mode needs an ElevenLabs key."},
	ByOpenAI: {title: "OpenAI", words: "OpenAI", missing: "Voice mode needs an OpenAI key.",
		http: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}},
	ByServer: {title: "Own server", words: "Your speech server", exact: true, own: true, missing: "Voice mode needs the address of your speech server.",
		http: ownserver.Client(0)},
}

// speechProvider reads the id of a provider. A voice without one is from
// ElevenLabs: that was the first, and older apps and bots name no other.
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
	openAIHears  = "gpt-live-transcribe" // in a call
	openAIWrites = "gpt-transcribe"      // a recording
	openAISpeaks = "gpt-realtime-2.1-mini"
)

// Provider is a speech provider for the apps.
type Provider struct {
	ID   SpeechProvider `json:"id"`
	Name string         `json:"name"`
	// Ready: it has its key or its address, and is turned on.
	Ready bool `json:"ready"`
	Exact bool `json:"exact"`
}

// Providers lists the speech providers.
func (s *Service) Providers(ctx context.Context) []Provider {
	var out []Provider
	for _, id := range []SpeechProvider{ByElevenLabs, ByOpenAI, ByServer} {
		_, err := reach(ctx, s.d.Store, id)
		out = append(out, Provider{ID: id, Name: providers[id].title, Ready: err == nil, Exact: providers[id].exact})
	}
	return out
}

const codeNeedsKey = "voice_needs_key"

// reach returns how to reach a provider, or an httpx.Error that says what is
// missing. For ElevenLabs only the key counts.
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

// missing says why the chosen providers cannot be used (nil = they can).
func missing(ctx context.Context, st *store.Store, set Settings) error {
	for _, id := range []SpeechProvider{set.ListenWith, set.SpeakWith} {
		if _, err := reach(ctx, st, id); err != nil {
			return err
		}
	}
	return nil
}

// openAIVoices are the voices of the realtime model; OpenAI recommends the
// first two.
var openAIVoices = []string{"marin", "cedar", "alloy", "ash", "ballad", "coral", "echo", "sage", "shimmer", "verse"}

// VoicesOf lists the voices of a provider.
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

// Voice is the chosen voice of the provider that speaks.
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

// withServerDefaults fills in what was not chosen for the user's server: the
// first model and the first voice it has. A server without lists gets the
// model names that OpenAI's own API would take.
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

// SpeechService is how the worker reaches a provider with OpenAI's API.
type SpeechService struct {
	Provider SpeechProvider `json:"provider"`
	// BaseURL is empty when this server does the speaking (see OpenAISpeech).
	BaseURL string `json:"baseUrl"`
	APIKey  string `json:"apiKey"`
	Model   string `json:"model"`
	Voice   string `json:"voice,omitempty"`
}

// services are the worker's ways to hear and to speak; nil = ElevenLabs.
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

// answering checks before a call that the user's own server is there: it may
// be a computer that sleeps.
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
		return httpx.Err(409, why.Code, why.Message, why.Hint) // the call cannot start
	}
	return err
}
