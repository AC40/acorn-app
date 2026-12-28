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

const AgentName = "acorn-voice"

type Session struct {
	ID       string
	BotID    string
	ThreadID string
	Room     string
	DeviceID string
	Started  time.Time

	mu                  sync.Mutex
	sent                map[string]bool
	lastUser            string
	asks                map[string]*askState
	inexact             bool
	ownHears, ownSpeaks bool
	lines               lines
}

type liveSession struct {
	*Session
	seen time.Time
}

type Join struct {
	SessionID string `json:"sessionId"`
	URL       string `json:"url"`
	Token     string `json:"token"`
	Room      string `json:"room"`
}

type Status struct {
	State   string  `json:"state"`
	Message *string `json:"message"`
	Hint    *string `json:"hint"`
	Detail  *string `json:"detail"`
}

type Deps struct {
	Store         *store.Store
	Engine        *engine.Engine
	Bus           *events.Bus
	Log           *slog.Logger
	Approvals     *approvals.Service
	ElevenLabsURL string
	Usage         *usage.Service
	Learner       Learner
}

type Service struct {
	d   Deps
	lk  LiveKit
	sup *Supervisor

	workerSecret string

	mu       sync.Mutex
	sessions map[string]*liveSession

	setMu sync.Mutex

	life context.Context
	stop context.CancelFunc
	work sync.WaitGroup

	eleven *elevenLabs
	scribe *Scribe

	*Glossary
}

type LiveKit struct {
	URL        string
	ClientURL  string
	ClientPort string
	APIKey     string
	APISecret  string
}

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
	return &Service{d: d, lk: lk, sup: sup, workerSecret: workerSecret, sessions: map[string]*liveSession{}, life: life, stop: stop,
		eleven: eleven, scribe: &Scribe{eleven: eleven, terms: terms}, Glossary: terms}
}

func (s *Service) refuseNewSteps() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stop()
}

func (s *Service) Run(ctx context.Context) {
	<-ctx.Done()
	s.refuseNewSteps()
	s.work.Wait()
}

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

func (s *Service) WorkerSecret() string { return s.workerSecret }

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
	sess := &Session{ID: id, BotID: bot.ID, ThreadID: bot.ThreadID, Room: "acorn-" + id, DeviceID: deviceID, Started: now, sent: map[string]bool{}}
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
	s.sessions[id] = &liveSession{Session: sess, seen: now}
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

const joinTime = 15 * time.Minute

func (s *Service) forgetSilent() {
	s.mu.Lock()
	var gone []*Session
	for id, x := range s.sessions {
		if time.Since(x.seen) > joinTime {
			gone = append(gone, x.Session)
			delete(s.sessions, id)
		}
	}
	s.mu.Unlock()
	for _, x := range gone {
		x.lines.close()
	}
}

func (s *Service) InCall() bool {
	s.forgetSilent()
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.sessions) > 0
}

func (s *Service) End(id string) {
	s.mu.Lock()
	sess := s.sessions[id]
	delete(s.sessions, id)
	s.mu.Unlock()
	if sess != nil {
		sess.lines.close()
	}
}

func (s *Service) session(id string) (*Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if x, ok := s.sessions[id]; ok {
		x.seen = time.Now()
		return x.Session, nil
	}
	return nil, httpx.Err(404, "voice_session_not_found", "This voice session has ended.", "Start voice mode again.")
}

type WorkerConfig struct {
	SessionID  string         `json:"sessionId"`
	BotID      string         `json:"botId"`
	BotName    string         `json:"botName"`
	ThreadID   string         `json:"threadId"`
	ElevenLabs string         `json:"elevenLabsKey"`
	Hear       *SpeechService `json:"hear,omitempty"`
	Speak      *SpeechService `json:"speak,omitempty"`
	Settings   Settings       `json:"settings"`
	Talker     *Talker        `json:"talker"`
	Decider    *Decider       `json:"decider"`
	Prompt     string         `json:"prompt"`
	Terms      []Term         `json:"terms"`
	Keyterms   []string       `json:"keyterms"`
	VoicePrint *WorkerPrint   `json:"voicePrint,omitempty"`
}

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
	key, err := s.eleven.key(ctx)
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

func (t *tracker) follow(ctx context.Context, sub *events.Sub, emit func(TurnEvent) error) error {
	return followBus(ctx, sub, emit, func(ev events.Event) ([]TurnEvent, bool) {
		out := t.handle(ev)
		return out, t.done
	})
}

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
