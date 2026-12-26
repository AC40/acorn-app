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
	"acorn/internal/deps"
	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/events"
	"acorn/internal/httpx"
	"acorn/internal/store"
	"acorn/internal/usage"
)

// AgentName is the name the worker registers with; tokens dispatch it.
const AgentName = "acorn-voice"

// Session is one voice conversation (one LiveKit room).
type Session struct {
	ID       string
	BotID    string
	ThreadID string
	Room     string
	DeviceID string
	Started  time.Time

	seen time.Time // when the worker last asked something (Service.mu)

	mu       sync.Mutex
	sent     map[string]bool // client ids of the messages this call has sent
	lastUser string          // the item of the last line the user spoke
	asks     map[string]*askState
	inexact  bool // the voice of this call may change words (see spoken in rights.go)
	// A server of the user hears or speaks in this call: that costs nothing.
	ownHears, ownSpeaks bool
	lines               lines // to OpenAI, when that speaks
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
	// ElevenLabsURL is another address of ElevenLabs. "" means the one of
	// ACORN_ELEVENLABS_URL, else the real one.
	ElevenLabsURL string
	// Usage counts what calls use, and knows the spending limits.
	Usage *usage.Service
	// Learner makes voice prints (nil: that of the supervisor, if there is one).
	Learner Learner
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

	setMu sync.Mutex // one change of the settings at a time

	life context.Context // of the steps beside the calls
	stop context.CancelFunc
	work sync.WaitGroup

	eleven *elevenLabs
	scribe *Scribe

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
	deps.Check("voice", d, "Log", "Learner")
	if d.Log == nil {
		d.Log = slog.Default()
	}
	if d.Learner == nil && sup != nil {
		d.Learner = &venvLearner{sup: sup}
	}
	eleven, terms := newElevenLabs(d.Store, d.ElevenLabsURL), NewGlossary(d.Store)
	life, stop := context.WithCancel(context.Background())
	return &Service{d: d, lk: lk, sup: sup, workerSecret: workerSecret, sessions: map[string]*Session{}, life: life, stop: stop,
		eleven: eleven, scribe: &Scribe{eleven: eleven, terms: terms}, Glossary: terms}
}

// Run waits for the end of the server, and then for the steps beside the calls:
// they read the store.
func (s *Service) Run(ctx context.Context) {
	<-ctx.Done()
	s.mu.Lock()
	s.stop() // under the lock: no step begins while Run waits
	s.mu.Unlock()
	s.work.Wait()
}

// beside runs a step that nobody waits for. problem is what the log says when
// it fails.
func (s *Service) beside(problem string, step func(context.Context) error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.life.Err() != nil {
		return
	}
	s.work.Go(func() {
		if err := step(s.life); err != nil && s.life.Err() == nil {
			s.d.Log.Warn("voice: "+problem, "err", err)
		}
	})
}

// WorkerSecret is the bearer token the worker uses.
func (s *Service) WorkerSecret() string { return s.workerSecret }

// Status reports whether voice mode works right now.
func (s *Service) Status(ctx context.Context) Status {
	set, err := s.Settings(ctx)
	if err == nil {
		err = missing(ctx, s.d.Store, set)
	}
	var why *httpx.Error
	if errors.As(err, &why) && why.Code == codeNeedsKey {
		return Status{State: "needs_key", Message: domain.Ptr(why.Message), Hint: domain.Ptr(why.Hint)}
	}
	if err != nil {
		return Status{State: "error", Message: domain.Ptr("The voice settings cannot be read."), Hint: domain.Ptr(err.Error())}
	}
	if s.sup != nil {
		return s.sup.Status()
	}
	return Status{State: "ready"}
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
		return Join{}, httpx.Err(409, "voice_"+st.State, msg, hint)
	}
	set, err := s.Settings(ctx)
	if err != nil {
		return Join{}, err
	}
	if err := s.answering(ctx, voiceFor(set, &bot)); err != nil {
		return Join{}, err
	}
	if s.sup != nil && !s.sup.WaitWorker(ctx) {
		return Join{}, httpx.Err(409, "voice_starting", "Voice mode is still starting.", "Try again in a few seconds.")
	}
	if err := s.d.Usage.MaySpend(ctx, bot.ID, 0); err != nil {
		return Join{}, noNewCall(err)
	}
	id := newID("vs")
	now := time.Now()
	sess := &Session{ID: id, BotID: bot.ID, ThreadID: bot.ThreadID, Room: "acorn-" + id, DeviceID: deviceID, Started: now, seen: now, sent: map[string]bool{}}
	meta, _ := json.Marshal(map[string]string{"sessionId": id})
	tok, err := Token(s.lk.APIKey, s.lk.APISecret, Grant{
		Identity: "user-" + deviceID, Name: "You", Room: sess.Room, TTL: joinTime,
		AgentName: AgentName, AgentMetadata: string(meta),
	})
	if err != nil {
		return Join{}, err
	}
	s.forgetSilent()
	s.mu.Lock()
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

// joinTime is how long an app can join a call. The worker of a call reports
// every minute (agent/used.py), so a call it was silent about for so long is
// one that nobody joined, or whose worker died.
const joinTime = 15 * time.Minute

func (s *Service) forgetSilent() {
	s.mu.Lock()
	var gone []*Session
	for id, x := range s.sessions {
		if time.Since(x.seen) > joinTime {
			gone = append(gone, x)
			delete(s.sessions, id)
		}
	}
	s.mu.Unlock()
	for _, x := range gone {
		x.lines.close()
	}
}

// InCall reports whether the user talks with a bot right now.
func (s *Service) InCall() bool {
	s.forgetSilent()
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.sessions) > 0
}

// End forgets a session (the worker calls it when the room closes).
func (s *Service) End(id string) {
	s.mu.Lock()
	sess := s.sessions[id]
	delete(s.sessions, id)
	s.mu.Unlock()
	if sess != nil {
		sess.lines.close()
	}
}

// session is a call that the worker asks about.
func (s *Service) session(id string) (*Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if x, ok := s.sessions[id]; ok {
		x.seen = time.Now()
		return x, nil
	}
	return nil, httpx.Err(404, "voice_session_not_found", "This voice session has ended.", "Start voice mode again.")
}

// WorkerConfig is what the worker needs for one session.
type WorkerConfig struct {
	SessionID  string `json:"sessionId"`
	BotID      string `json:"botId"`
	BotName    string `json:"botName"`
	ThreadID   string `json:"threadId"`
	ElevenLabs string `json:"elevenLabsKey"`
	// Hear and Speak are set when ElevenLabs does not do it.
	Hear     *SpeechService `json:"hear,omitempty"`
	Speak    *SpeechService `json:"speak,omitempty"`
	Settings Settings       `json:"settings"`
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
	// VoicePrint tells the user from others (nil: they have not taught their
	// voice).
	VoicePrint *WorkerPrint `json:"voicePrint,omitempty"`
}

// Config returns the worker's settings for a session.
func (s *Service) Config(ctx context.Context, id string) (WorkerConfig, error) {
	sess, err := s.session(id)
	if err != nil {
		return WorkerConfig{}, err
	}
	set, err := s.Settings(ctx)
	if err != nil {
		return WorkerConfig{}, err
	}
	if err := missing(ctx, s.d.Store, set); err != nil {
		return WorkerConfig{}, err
	}
	key, err := s.eleven.key(ctx) // "" when others hear and speak
	if err != nil {
		return WorkerConfig{}, err
	}
	bot, err := s.d.Store.Bot(ctx, sess.BotID)
	if err != nil {
		return WorkerConfig{}, err
	}
	if set, err = s.withServerDefaults(ctx, voiceFor(set, &bot)); err != nil {
		return WorkerConfig{}, err
	}
	out := WorkerConfig{SessionID: id, BotID: bot.ID, BotName: bot.Name, ThreadID: bot.ThreadID, ElevenLabs: key, Settings: set}
	if out.Hear, out.Speak, err = s.services(ctx, set); err != nil {
		return WorkerConfig{}, err
	}
	sess.mu.Lock()
	hears, speaks := providers[set.ListenWith], providers[set.SpeakWith]
	sess.inexact, sess.ownHears, sess.ownSpeaks = !speaks.exact, hears.own, speaks.own
	sess.mu.Unlock()
	if out.Terms, err = s.Terms(ctx); err != nil {
		return WorkerConfig{}, err
	}
	out.Keyterms = s.keyterms(ctx, bot, set.CallWords, out.Terms)
	out.Decider = s.decider(ctx)
	out.VoicePrint = s.workerPrint(ctx)
	if out.Talker = s.talker(ctx, set.Talker); out.Talker != nil {
		out.Prompt = s.d.Engine.CallPrompt(ctx, bot) + termsNote(out.Terms)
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
		return httpx.Invalid("Nothing was said.", "")
	}
	clientID := newID("voice")
	sess.mu.Lock()
	sess.sent[clientID] = true
	sess.mu.Unlock()

	sub, _, _, _ := s.d.Bus.Subscribe(0, 4096)
	defer sub.Close()
	t := newTracker(sess.ThreadID, clientID)
	it, err := s.d.Engine.SendUserMessage(ctx, sess.BotID, engine.MessageInput{Text: text, Voice: true, ClientID: clientID})
	if err != nil {
		return err
	}
	t.userItemID = it.ID
	return t.follow(ctx, sub, emit)
}

// follow passes the reply of a turn to emit until the turn or ctx ends.
func (t *tracker) follow(ctx context.Context, sub *events.Sub, emit func(TurnEvent) error) error {
	return followBus(ctx, sub, emit, func(ev events.Event) ([]TurnEvent, bool) {
		out := t.handle(ev)
		return out, t.done
	})
}

// followBus passes what handle makes of each event to emit, until handle says
// that it is done or ctx ends.
func followBus(ctx context.Context, sub *events.Sub, emit func(TurnEvent) error, handle func(events.Event) (out []TurnEvent, done bool)) error {
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case ev, ok := <-sub.C:
			if !ok {
				return httpx.Err(500, "voice_events_lost", "The server fell behind while it followed the bot.", "Try again.")
			}
			out, done := handle(ev)
			for _, x := range out {
				if err := emit(x); err != nil {
					return err
				}
			}
			if done {
				return nil
			}
		}
	}
}

// Cancel stops the bot's turn for a session (the user interrupted it).
// A turn that answers something else goes on: a typed message, a voice memo,
// a routine or another call.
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
		if json.Unmarshal(it.Data, &d) != nil {
			return false
		}
		sess.mu.Lock()
		defer sess.mu.Unlock()
		return sess.sent[domain.Deref(d.ClientID)]
	})
}

func newID(prefix string) string {
	b := make([]byte, 9)
	_, _ = rand.Read(b)
	return prefix + "_" + hex.EncodeToString(b)
}
