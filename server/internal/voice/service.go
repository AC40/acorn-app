// Package voice runs Acorn's voice mode: a LiveKit room per conversation,
// an agent worker that hears the user (ElevenLabs speech-to-text, turn
// detection, interruptions) and speaks the bot's reply (ElevenLabs
// text-to-speech). The bot itself stays the brain: the worker sends what
// the user said to the bot's thread as a voice message and streams the
// reply back through Turn.
//
// The server starts livekit-server and the worker itself (see
// supervisor.go), so a voice setup is one Acorn service. ACORN_LIVEKIT_URL,
// ACORN_LIVEKIT_KEY and ACORN_LIVEKIT_SECRET point it at another LiveKit
// server (for example LiveKit Cloud) instead.
package voice

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"

	"log/slog"
	"net"
	"strings"
	"sync"
	"time"

	"acorn/internal/approvals"
	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/events"
	"acorn/internal/features"
	"acorn/internal/store"
)

// AgentName is the name the worker registers with; tokens dispatch it.
const AgentName = "acorn-voice"

// ProviderID is the voice provider voice mode uses.
const ProviderID = domain.ProviderElevenLabs

// Error is a voice error with words for the user.
type Error struct {
	Status  int
	Code    string
	Message string
	Hint    string
}

func (e *Error) Error() string { return e.Message }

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
		Answer: AnswerAll, CallWords: []string{"Acorn"}}
}

const settingsKey = "voice_settings"

// Session is one voice conversation (one LiveKit room).
type Session struct {
	ID       string    `json:"id"`
	BotID    string    `json:"botId"`
	ThreadID string    `json:"threadId"`
	Room     string    `json:"room"`
	DeviceID string    `json:"-"`
	Started  time.Time `json:"startedAt"`

	mu       sync.Mutex
	clientID string // of the voice message whose reply is streaming
	lastUser string // the item of the last line the user spoke
	asks     map[string]*askState
}

// Join is what an app needs to join a voice session.
type Join struct {
	SessionID string `json:"sessionId"`
	URL       string `json:"url"`
	Token     string `json:"token"`
	Room      string `json:"room"`
}

// Status says whether voice mode can be used, and if not, why.
type Status struct {
	// State: "ready", "needs_key", "setting_up", "error", "unavailable".
	State   string  `json:"state"`
	Message *string `json:"message"`
	Hint    *string `json:"hint"`
	// Detail is the setup step (for "setting_up").
	Detail *string `json:"detail"`
}

// Deps are what the service needs.
type Deps struct {
	Store  *store.Store
	Engine *engine.Engine
	Bus    *events.Bus
	Log    *slog.Logger
	// Approvals takes the answers the user gives aloud (see asks.go).
	Approvals *approvals.Service
}

// Service is voice mode on the server.
type Service struct {
	d   Deps
	lk  LiveKit
	sup *Supervisor // nil with an external LiveKit server and no worker

	// workerSecret authenticates the worker's calls to /api/internal/voice.
	workerSecret string

	mu       sync.Mutex
	sessions map[string]*Session

	*Glossary // names and terms
}

// LiveKit is where the LiveKit server is.
type LiveKit struct {
	// URL is how the worker on this machine reaches it (ws://127.0.0.1:7880).
	URL string
	// ClientURL is how apps reach it. Empty: ws://<the host the app used
	// for Acorn>:<ClientPort>.
	ClientURL  string
	ClientPort string
	APIKey     string
	APISecret  string
}

// New makes the service. sup may be nil (tests, external worker).
func New(d Deps, lk LiveKit, sup *Supervisor, workerSecret string) *Service {
	if d.Log == nil {
		d.Log = slog.Default()
	}
	return &Service{d: d, lk: lk, sup: sup, workerSecret: workerSecret, sessions: map[string]*Session{}, Glossary: NewGlossary(d.Store)}
}

// WorkerSecret is the bearer token the worker uses.
func (s *Service) WorkerSecret() string { return s.workerSecret }

// Wanted reports whether calls can be wanted: there is a key, and voice is on.
func (s *Service) Wanted(ctx context.Context) bool {
	key, _ := s.key(ctx)
	return key != "" && features.On(ctx, s.d.Store, features.Voice)
}

// Status reports whether voice mode works right now.
func (s *Service) Status(ctx context.Context) Status {
	key, _ := s.key(ctx)
	if key == "" {
		return Status{State: "needs_key", Message: ptr("Voice mode needs an ElevenLabs key."),
			Hint: ptr("Add it in Settings › Voice.")}
	}
	if s.sup != nil {
		return s.sup.Status()
	}
	return Status{State: "ready"}
}

// Settings returns the saved voice settings (defaults filled in).
func (s *Service) Settings(ctx context.Context) (Settings, error) {
	out := DefaultSettings()
	raw, err := s.d.Store.Setting(ctx, settingsKey)
	if err != nil || raw == "" {
		return out, err
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return DefaultSettings(), nil
	}
	if out.VoiceID == "" {
		out.VoiceID, out.VoiceName = defaultVoiceID, defaultVoiceName
	}
	if out.Model == "" {
		out.Model = defaultModel
	}
	if out.Speed == 0 {
		out.Speed = 1
	}
	if out.Answer != AnswerName {
		out.Answer = AnswerAll
	}
	out.CallWords = domain.NonNil(out.CallWords)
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
}

// SaveSettings applies a patch and returns the new settings.
func (s *Service) SaveSettings(ctx context.Context, p SettingsPatch) (Settings, error) {
	cur, err := s.Settings(ctx)
	if err != nil {
		return cur, err
	}
	if p.VoiceID != nil {
		v := strings.TrimSpace(*p.VoiceID)
		if v == "" || len(v) > 64 || strings.ContainsAny(v, "/?# ") {
			return cur, &Error{400, "invalid_input", "That voice id is not valid.", "Pick a voice from the list."}
		}
		cur.VoiceID = v
		cur.VoiceName = ""
	}
	if p.VoiceName != nil {
		cur.VoiceName = strings.TrimSpace(*p.VoiceName)
	}
	if p.Model != nil {
		ok := false
		for _, m := range Models {
			ok = ok || m.ID == *p.Model
		}
		if !ok {
			return cur, &Error{400, "invalid_input", "Unknown voice model " + *p.Model + ".", "Pick one from the list."}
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
			return cur, &Error{400, "invalid_input", "The speed must be between 0.8 and 1.2.", ""}
		}
		cur.Speed = *p.Speed
	}
	if p.Interruptions != nil {
		cur.Interruptions = *p.Interruptions
	}
	if p.Talker != nil {
		if *p.Talker != "" && *p.Talker != TalkerOff && talkerByID(*p.Talker) == nil {
			return cur, &Error{400, "invalid_input", "Unknown conversation model " + *p.Talker + ".", "Pick one from the list."}
		}
		cur.Talker = *p.Talker
	}
	if p.Answer != nil {
		if *p.Answer != AnswerAll && *p.Answer != AnswerName {
			return cur, &Error{400, "invalid_input", "Unknown choice " + *p.Answer + ".", "Use all or name."}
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
	raw, _ := json.Marshal(cur)
	if err := s.d.Store.SetSetting(ctx, settingsKey, string(raw)); err != nil {
		return cur, err
	}
	return cur, nil
}

func languageCode(in string) (string, error) {
	l := strings.ToLower(strings.TrimSpace(in))
	if len(l) > 8 || strings.ContainsAny(l, " /") {
		return "", &Error{400, "invalid_input", "That language code is not valid.", "Use a code like en or de, or leave it empty to detect the language."}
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
			return nil, &Error{400, "invalid_input", "“" + w + "” does not work as a call word.", "Use 3 to 20 letters."}
		}
		seen[k] = true
		out = append(out, w)
	}
	if len(out) > maxCallWords {
		return nil, &Error{400, "invalid_input", "These are too many call words.", "Five are the most."}
	}
	return out, nil
}

// key returns the ElevenLabs key ("" when there is none or it is off).
func (s *Service) key(ctx context.Context) (string, error) {
	p, err := s.d.Store.Provider(ctx, ProviderID)
	if errors.Is(err, store.ErrNotFound) {
		return "", nil
	}
	if err != nil || !p.Enabled {
		return "", err
	}
	return s.d.Store.ProviderKey(ctx, ProviderID)
}

// Start opens a voice session for a bot and returns how to join it.
// host is the host name the app used to reach Acorn; the app reaches
// LiveKit on the same host unless ClientURL says otherwise.
func (s *Service) Start(ctx context.Context, bot domain.Bot, deviceID, host string) (Join, error) {
	if st := s.Status(ctx); st.State != "ready" {
		msg, hint := "Voice mode is not ready.", ""
		if st.Message != nil {
			msg = *st.Message
		}
		if st.Hint != nil {
			hint = *st.Hint
		}
		return Join{}, &Error{409, "voice_" + st.State, msg, hint}
	}
	if s.sup != nil && !s.sup.WaitWorker(ctx) {
		return Join{}, &Error{409, "voice_starting", "Voice mode is still starting.", "Try again in a few seconds."}
	}
	id := newID("vs")
	sess := &Session{ID: id, BotID: bot.ID, ThreadID: bot.ThreadID, Room: "acorn-" + id, DeviceID: deviceID, Started: time.Now()}
	meta, _ := json.Marshal(map[string]string{"sessionId": id})
	tok, err := Token(s.lk.APIKey, s.lk.APISecret, Grant{
		Identity: "user-" + deviceID, Name: "You", Room: sess.Room, TTL: 15 * time.Minute,
		AgentName: AgentName, AgentMetadata: string(meta),
	})
	if err != nil {
		return Join{}, err
	}
	s.mu.Lock()
	s.prune()
	s.sessions[id] = sess
	s.mu.Unlock()
	return Join{SessionID: id, URL: s.clientURL(host), Token: tok, Room: sess.Room}, nil
}

func (s *Service) clientURL(host string) string {
	if s.lk.ClientURL != "" {
		return s.lk.ClientURL
	}
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	if host == "" {
		host = "127.0.0.1"
	}
	port := s.lk.ClientPort
	if port == "" {
		port = "7880"
	}
	return "ws://" + net.JoinHostPort(host, port)
}

// prune forgets sessions older than a day (the worker ends them earlier).
func (s *Service) prune() {
	for id, x := range s.sessions {
		if time.Since(x.Started) > 24*time.Hour {
			delete(s.sessions, id)
		}
	}
}

// End forgets a session (the worker calls it when the room closes).
func (s *Service) End(id string) {
	s.mu.Lock()
	delete(s.sessions, id)
	s.mu.Unlock()
}

func (s *Service) session(id string) (*Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if x, ok := s.sessions[id]; ok {
		return x, nil
	}
	return nil, &Error{404, "voice_session_not_found", "This voice session has ended.", "Start voice mode again."}
}

// WorkerConfig is what the worker needs for one session.
type WorkerConfig struct {
	SessionID  string   `json:"sessionId"`
	BotID      string   `json:"botId"`
	BotName    string   `json:"botName"`
	ThreadID   string   `json:"threadId"`
	ElevenLabs string   `json:"elevenLabsKey"`
	Settings   Settings `json:"settings"`
	// Talker is the fast model that talks (nil: the bot's brain answers).
	Talker *Talker `json:"talker"`
	// Decider tells whether the bot is meant when its name is said (nil: the
	// worker goes by where the name stands).
	Decider *Decider `json:"decider"`
	// Prompt is what the talker knows about the bot and the user.
	Prompt string `json:"prompt"`
	// Terms are the user's names and terms, Keyterms what recognition
	// listens for (they and the names of the bots).
	Terms    []Term   `json:"terms"`
	Keyterms []string `json:"keyterms"`
}

// Config returns the worker's settings for a session.
func (s *Service) Config(ctx context.Context, id string) (WorkerConfig, error) {
	sess, err := s.session(id)
	if err != nil {
		return WorkerConfig{}, err
	}
	key, err := s.key(ctx)
	if err != nil {
		return WorkerConfig{}, err
	}
	if key == "" {
		return WorkerConfig{}, &Error{409, "voice_needs_key", "Voice mode needs an ElevenLabs key.", "Add it in Settings › Voice."}
	}
	set, err := s.Settings(ctx)
	if err != nil {
		return WorkerConfig{}, err
	}
	bot, err := s.d.Store.Bot(ctx, sess.BotID)
	if err != nil {
		return WorkerConfig{}, err
	}
	out := WorkerConfig{SessionID: id, BotID: bot.ID, BotName: bot.Name, ThreadID: bot.ThreadID, ElevenLabs: key, Settings: voiceFor(set, &bot)}
	if out.Terms, err = s.Terms(ctx); err != nil {
		return WorkerConfig{}, err
	}
	out.Keyterms = s.keyterms(ctx, bot, set.CallWords, out.Terms)
	out.Decider = s.decider(ctx)
	if out.Talker = s.talker(ctx, set.Talker); out.Talker != nil {
		if out.Prompt, err = s.d.Engine.CallPrompt(ctx, bot); err != nil {
			return WorkerConfig{}, err
		}
		out.Prompt += termsNote(out.Terms)
	}
	return out, nil
}

// Turn sends what the user said to the bot as a voice message and calls
// emit for each part of the reply until the turn ends or ctx ends.
func (s *Service) Turn(ctx context.Context, id, text string, emit func(TurnEvent) error) error {
	sess, err := s.session(id)
	if err != nil {
		return err
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return &Error{400, "invalid_input", "Nothing was said.", ""}
	}
	clientID := newID("voice")
	sess.mu.Lock()
	sess.clientID = clientID
	sess.mu.Unlock()

	sub, _, _, _ := s.d.Bus.Subscribe(0, 4096)
	defer sub.Close()
	t := newTracker(sess.ThreadID, clientID)
	it, err := s.d.Engine.SendUserMessage(ctx, sess.BotID, engine.MessageInput{Text: text, Voice: true, ClientID: clientID})
	if err != nil {
		return err
	}
	t.userItemID = it.ID
	return follow(ctx, sub, t, emit)
}

// follow passes a turn's events to emit until the turn or ctx ends.
func follow(ctx context.Context, sub *events.Sub, t *tracker, emit func(TurnEvent) error) error {
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case ev, ok := <-sub.C:
			if !ok {
				return &Error{500, "voice_events_lost", "The server fell behind while streaming the reply.", "Say it again."}
			}
			for _, out := range t.handle(ev) {
				if err := emit(out); err != nil {
					return err
				}
			}
			if t.done {
				return nil
			}
		}
	}
}

// Cancel stops the bot's turn for a session (the user interrupted it).
// Only a turn that answers this session's voice message is stopped.
func (s *Service) Cancel(ctx context.Context, id string) bool {
	sess, err := s.session(id)
	if err != nil {
		return false
	}
	return s.d.Engine.CancelInput(sess.BotID, func(input string) bool {
		it, err := s.d.Store.Item(ctx, input)
		if err != nil || it.Kind != domain.KindUserMessage {
			return false
		}
		var d domain.UserMessageData
		// A typed message or a routine is not ours to stop.
		return json.Unmarshal(it.Data, &d) == nil && d.Voice
	})
}

func newID(prefix string) string {
	b := make([]byte, 9)
	_, _ = rand.Read(b)
	return prefix + "_" + hex.EncodeToString(b)
}

func ptr[T any](v T) *T { return &v }
