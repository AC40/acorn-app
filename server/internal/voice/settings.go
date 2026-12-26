package voice

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"acorn/internal/domain"
	"acorn/internal/httpx"
	"acorn/internal/store"
)

const settingsKey = "voice_settings"

// Settings are the user's voice choices (Settings › Voice).
type Settings struct {
	// VoiceID is the ElevenLabs voice; VoiceName its name for the apps.
	VoiceID   string `json:"voiceId"`
	VoiceName string `json:"voiceName"`
	// Model is the ElevenLabs text-to-speech model.
	Model string `json:"model"`
	// Language is a language code for recognition and speech ("" = detect).
	Language string `json:"language"`
	// SecondLanguage is spoken as well: recognition listens for these two and
	// no other. Only with Language.
	SecondLanguage string `json:"secondLanguage"`
	// Speed of the voice, 0.8 to 1.2.
	Speed float64 `json:"speed"`
	// Interruptions: speaking while the bot talks stops it.
	Interruptions bool `json:"interruptions"`
	// Talker is the model that talks in a call: "" picks the best fast one
	// there is a key for, "off" lets the bot's own brain answer every turn,
	// otherwise an id from Talkers.
	Talker string `json:"talker"`
	// Answer is when the bot answers in a call: AnswerAll, or AnswerName for
	// only when it is called by name. The app and the user's words can change
	// it during a call.
	Answer string `json:"answer"`
	// CallWords are what the bot answers to besides its name.
	CallWords []string `json:"callWords"`
	// ListenWith and SpeakWith are the providers of speech (providers.go).
	// The fields above keep the ElevenLabs voice and model, these the rest,
	// so that switching back brings the old voice back.
	ListenWith SpeechProvider `json:"listenWith"`
	SpeakWith  SpeechProvider `json:"speakWith"`
	// OpenAIVoice is one of openAIVoices.
	OpenAIVoice string `json:"openaiVoice"`
	// The user's own server: its voice and models ("" = the first it has).
	ServerVoice       string `json:"serverVoice"`
	ServerSpeakModel  string `json:"serverSpeakModel"`
	ServerListenModel string `json:"serverListenModel"`
}

// When a bot answers.
const (
	AnswerAll  = "all"
	AnswerName = "name"
)

// maxCallWords is how many words a bot can be called by besides its name.
const maxCallWords = 5

// Default voice: "George" (a premade ElevenLabs voice every account has).
const (
	defaultVoiceID   = "JBFqnCBsd6RMkjVDRZzb"
	defaultVoiceName = "George"
	defaultModel     = "eleven_flash_v2_5"
)

// Models are the text-to-speech models the apps offer.
var Models = []Model{
	{ID: "eleven_flash_v2_5", Name: "Flash v2.5", Description: "Fastest answers (about 75 ms), 32 languages."},
	{ID: "eleven_turbo_v2_5", Name: "Turbo v2.5", Description: "A little slower, a little richer."},
	{ID: "eleven_multilingual_v2", Name: "Multilingual v2", Description: "Most natural, slowest to start."},
}

// Model is a text-to-speech model.
type Model struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

// DefaultSettings are used until the user changes something.
func DefaultSettings() Settings {
	return Settings{VoiceID: defaultVoiceID, VoiceName: defaultVoiceName, Model: defaultModel, Speed: 1, Interruptions: true,
		Answer: AnswerAll, CallWords: []string{"Acorn"}, ListenWith: ByElevenLabs, SpeakWith: ByElevenLabs, OpenAIVoice: openAIVoices[0]}
}

// Settings returns the saved voice settings (defaults filled in).
func (s *Service) Settings(ctx context.Context) (Settings, error) {
	return readSettings(ctx, s.d.Store)
}

func readSettings(ctx context.Context, st *store.Store) (Settings, error) {
	out := DefaultSettings()
	raw, err := st.Setting(ctx, settingsKey)
	if err != nil || raw == "" {
		return out, err
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return out, fmt.Errorf("read the voice settings: %w", err)
	}
	return out, nil
}

// SettingsPatch changes some settings.
type SettingsPatch struct {
	VoiceID       *string  `json:"voiceId"`
	VoiceName     *string  `json:"voiceName"`
	Model         *string  `json:"model"`
	Language      *string  `json:"language"`
	Second        *string  `json:"secondLanguage"`
	Speed         *float64 `json:"speed"`
	Interruptions *bool    `json:"interruptions"`
	Talker        *string  `json:"talker"`

	Answer    *string   `json:"answer"`
	CallWords *[]string `json:"callWords"`

	ProviderPatch
}

// ProviderPatch is the part of SettingsPatch about the providers of speech.
type ProviderPatch struct {
	ListenWith        *SpeechProvider `json:"listenWith"`
	SpeakWith         *SpeechProvider `json:"speakWith"`
	OpenAIVoice       *string         `json:"openaiVoice"`
	ServerVoice       *string         `json:"serverVoice"`
	ServerSpeakModel  *string         `json:"serverSpeakModel"`
	ServerListenModel *string         `json:"serverListenModel"`
}

func (p ProviderPatch) apply(cur *Settings) error {
	for _, f := range []struct {
		in *SpeechProvider
		to *SpeechProvider
	}{{p.ListenWith, &cur.ListenWith}, {p.SpeakWith, &cur.SpeakWith}} {
		if f.in == nil {
			continue
		}
		if _, ok := providers[*f.in]; !ok {
			return httpx.Invalid("Unknown voice provider "+string(*f.in)+".", "Pick one from the list.")
		}
		*f.to = *f.in
	}
	if p.OpenAIVoice != nil {
		if !slices.Contains(openAIVoices, *p.OpenAIVoice) {
			return httpx.Invalid("OpenAI has no voice "+*p.OpenAIVoice+".", "Pick one from the list.")
		}
		cur.OpenAIVoice = *p.OpenAIVoice
	}
	if p.ServerVoice != nil {
		v := strings.TrimSpace(*p.ServerVoice)
		if v != "" {
			if err := validVoice(v); err != nil {
				return err
			}
		}
		cur.ServerVoice = v
	}
	for _, f := range []struct {
		in *string
		to *string
	}{{p.ServerSpeakModel, &cur.ServerSpeakModel}, {p.ServerListenModel, &cur.ServerListenModel}} {
		if f.in == nil {
			continue
		}
		m := strings.TrimSpace(*f.in)
		if len(m) > 200 || strings.ContainsAny(m, " \n?#") {
			return httpx.Invalid("That model name is not valid.", "Pick one from the list.")
		}
		*f.to = m
	}
	return nil
}

// SaveSettings applies a patch and returns the new settings.
func (s *Service) SaveSettings(ctx context.Context, p SettingsPatch) (Settings, error) {
	s.setMu.Lock()
	defer s.setMu.Unlock()
	cur, err := s.Settings(ctx)
	if err != nil {
		return cur, err
	}
	if p.VoiceID != nil {
		v := strings.TrimSpace(*p.VoiceID)
		if err := validVoice(v); err != nil {
			return cur, err
		}
		cur.VoiceID = v
		cur.VoiceName = ""
	}
	if p.VoiceName != nil {
		cur.VoiceName = strings.TrimSpace(*p.VoiceName)
	}
	if p.Model != nil {
		if !slices.ContainsFunc(Models, func(m Model) bool { return m.ID == *p.Model }) {
			return cur, httpx.Invalid("Unknown voice model "+*p.Model+".", "Pick one from the list.")
		}
		cur.Model = *p.Model
	}
	if p.Language != nil {
		if cur.Language, err = languageCode(*p.Language); err != nil {
			return cur, err
		}
	}
	if p.Second != nil {
		if cur.SecondLanguage, err = languageCode(*p.Second); err != nil {
			return cur, err
		}
	}
	if cur.Language == "" || cur.SecondLanguage == cur.Language {
		cur.SecondLanguage = ""
	}
	if p.Speed != nil {
		if *p.Speed < 0.8 || *p.Speed > 1.2 {
			return cur, httpx.Invalid("The speed must be between 0.8 and 1.2.", "")
		}
		cur.Speed = *p.Speed
	}
	if p.Interruptions != nil {
		cur.Interruptions = *p.Interruptions
	}
	if p.Talker != nil {
		if *p.Talker != "" && *p.Talker != TalkerOff && talkerByID(*p.Talker) == nil {
			return cur, httpx.Invalid("Unknown conversation model "+*p.Talker+".", "Pick one from the list.")
		}
		cur.Talker = *p.Talker
	}
	if p.Answer != nil {
		if *p.Answer != AnswerAll && *p.Answer != AnswerName {
			return cur, httpx.Invalid("Unknown choice "+*p.Answer+".", "Use all or name.")
		}
		cur.Answer = *p.Answer
	}
	if p.CallWords != nil {
		words, err := callWords(*p.CallWords)
		if err != nil {
			return cur, err
		}
		cur.CallWords = words
	}
	if err := p.ProviderPatch.apply(&cur); err != nil {
		return cur, err
	}
	return cur, s.d.Store.SetSetting(ctx, settingsKey, string(domain.MustJSON(cur)))
}

func languageCode(in string) (string, error) {
	l := strings.ToLower(strings.TrimSpace(in))
	if len(l) > 8 || strings.ContainsAny(l, " /") {
		return "", httpx.Invalid("That language code is not valid.", "Use a code like en or de, or leave it empty to detect the language.")
	}
	return l, nil
}

// only is the language when just one is spoken, "" when it has to be detected.
func (s Settings) only() string {
	if s.SecondLanguage != "" {
		return ""
	}
	return s.Language
}

// callWords cleans a list of words to call a bot by.
func callWords(in []string) ([]string, error) {
	out, seen := []string{}, map[string]bool{}
	for _, w := range in {
		w = clean(w)
		k := strings.ToLower(w)
		if w == "" || seen[k] {
			continue
		}
		// A shorter one is part of too many words, a longer one is not
		// something recognition can listen for.
		if n := len([]rune(w)); n < 3 || n > maxKeyterm {
			return nil, httpx.Invalid("“"+w+"” does not work as a call word.", "Use 3 to 20 letters.")
		}
		seen[k] = true
		out = append(out, w)
	}
	if len(out) > maxCallWords {
		return nil, httpx.Invalid("These are too many call words.", "Five are the most.")
	}
	return out, nil
}
