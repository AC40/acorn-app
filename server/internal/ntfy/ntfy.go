// Package ntfy sends the news of the bots through an ntfy server
// (https://ntfy.sh, or one of the user), for phones that get no push from
// Acorn itself. It is off until the user turns it on, says nothing while an
// Acorn app is in use, and by default names only the bot and the kind of
// news: whoever runs the ntfy server can read what goes through it.
//
// What counts as news is decided by the same rules as in the apps
// (AcornKit/NotificationPolicy.swift), see policy.go. Nothing can be approved
// through ntfy: a message only leads back into Acorn.
package ntfy

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"acorn/internal/deps"
	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/httpx"
	"acorn/internal/ownserver"
	"acorn/internal/store"
)

// DefaultServer is the public server of the makers of ntfy.
const DefaultServer = "https://ntfy.sh"

const (
	settingKey = "ntfy"
	tokenKey   = "ntfy_token" // sealed
)

// Settings is what the user chose.
type Settings struct {
	Enabled bool   `json:"enabled"`
	Server  string `json:"server"`
	// Topic works like a password: who knows it can read along.
	Topic string `json:"topic"`
	// FullText puts what the bot says into the message.
	FullText  bool `json:"fullText"`
	Approvals bool `json:"approvals"`
	Answers   bool `json:"answers"`
	Notes     bool `json:"notes"`
	Errors    bool `json:"errors"`
}

// View is the answer of GET /api/ntfy.
type View struct {
	Settings
	HasToken bool `json:"hasToken"`
	// SubscribeURL shows the topic in a browser.
	SubscribeURL string `json:"subscribeUrl"`
	// Problem says why the last message did not get out.
	Problem *string `json:"problem"`
}

// Input changes the settings; missing fields stay as they are.
type Input struct {
	Enabled *bool   `json:"enabled"`
	Server  *string `json:"server"`
	// Topic "" makes a new random one.
	Topic *string `json:"topic"`
	// Token is write-only; "" removes it.
	Token     *string `json:"token"`
	FullText  *bool   `json:"fullText"`
	Approvals *bool   `json:"approvals"`
	Answers   *bool   `json:"answers"`
	Notes     *bool   `json:"notes"`
	Errors    *bool   `json:"errors"`
}

// Deps are what the service works with. Log has a default.
type Deps struct {
	Store *store.Store
	Bus   *events.Bus
	Log   *slog.Logger
	// AppOnline reports whether an Acorn app is in use; it shows the news then.
	AppOnline func(ctx context.Context) bool
	// Muted reports whether the user wants no notifications from a chat.
	Muted func(ctx context.Context, chatID string) bool
	// Scrub takes the secrets of the vault out of a text.
	Scrub func(ctx context.Context, text string) string
}

// Service sends the messages.
type Service struct {
	Deps
	http   *http.Client
	policy policy
	queue  chan letter // from the event stream to the sender

	mu      sync.Mutex // the stored settings with their token, and what follows
	changes int        // how often the settings were changed
	problem string     // of the settings as they are now
}

// target is where messages go. All of it is read at one moment, because the
// token is only for this server.
type target struct {
	Settings
	token    string
	tokenErr error
	change   int // Service.changes when it was read
}

// letter is a message on its way.
type letter struct {
	to target
	at time.Time
	message
}

// maxQueue is far more than comes together while a server is slow.
const maxQueue = 100

// New makes the service.
func New(d Deps) *Service {
	deps.Check("ntfy", d, "Log")
	if d.Log == nil {
		d.Log = slog.Default()
	}
	return &Service{Deps: d, http: ownserver.Client(20 * time.Second), queue: make(chan letter, maxQueue)}
}

func (s *Service) settings(ctx context.Context) (Settings, error) {
	c := Settings{Server: DefaultServer, Approvals: true, Answers: true, Notes: true, Errors: true}
	v, err := s.Store.Setting(ctx, settingKey)
	if err == nil && v != "" {
		err = json.Unmarshal([]byte(v), &c)
	}
	if err != nil {
		return Settings{}, fmt.Errorf("ntfy: read the settings: %w", err)
	}
	return c, nil
}

func (s *Service) target(ctx context.Context) (target, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, err := s.settings(ctx)
	if err != nil {
		return target{}, err
	}
	t := target{Settings: c, change: s.changes}
	t.token, t.tokenErr = s.Store.OpenSetting(ctx, tokenKey)
	return t, nil
}

// view needs s.mu.
func (s *Service) view(ctx context.Context, c Settings) (View, error) {
	token, err := s.Store.Setting(ctx, tokenKey)
	if err != nil {
		return View{}, err
	}
	v := View{Settings: c, HasToken: token != "", Problem: domain.StrPtr(s.problem)}
	if c.Topic != "" {
		v.SubscribeURL = c.Server + "/" + c.Topic
	}
	return v, nil
}

// Get returns the settings.
func (s *Service) Get(ctx context.Context) (View, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, err := s.settings(ctx)
	if err != nil {
		return View{}, err
	}
	return s.view(ctx, c)
}

// https://docs.ntfy.sh/publish/#picking-a-topic
var topicForm = regexp.MustCompile(`^[-_A-Za-z0-9]{1,64}$`)

// with returns the settings after a change.
func (c Settings) with(in Input) (Settings, error) {
	if in.Server != nil {
		u, err := ownserver.Clean(cmp.Or(strings.TrimSpace(*in.Server), DefaultServer))
		if err != nil {
			return c, httpx.Invalid(err.Error(), "")
		}
		c.Server = strings.TrimRight(u.String(), "/")
	}
	if in.Topic != nil {
		c.Topic = strings.TrimSpace(*in.Topic)
		if c.Topic != "" && !topicForm.MatchString(c.Topic) {
			return c, httpx.Invalid("A topic has only letters, numbers, - and _, and at most 64 of them.", "")
		}
	}
	if c.Topic == "" {
		c.Topic = "acorn-" + rand.Text()
	}
	for _, f := range []struct{ to, from *bool }{{&c.Enabled, in.Enabled}, {&c.FullText, in.FullText}, {&c.Approvals, in.Approvals},
		{&c.Answers, in.Answers}, {&c.Notes, in.Notes}, {&c.Errors, in.Errors}} {
		if f.from != nil {
			*f.to = *f.from
		}
	}
	return c, nil
}

// Set changes the settings.
func (s *Service) Set(ctx context.Context, in Input) (View, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	was, err := s.settings(ctx)
	if err != nil {
		return View{}, err
	}
	c, err := was.with(in)
	if err != nil {
		return View{}, err
	}
	token := strings.TrimSpace(domain.Deref(in.Token))
	if strings.ContainsAny(token, "\r\n\t ") {
		return View{}, httpx.Invalid("This is no access token. It starts with tk_ and has no spaces.", "")
	}
	s.changes++
	// The token belongs to the server it was entered for. The old one goes
	// first and the new one comes last, so that a write that fails in between
	// leaves no token rather than one beside the wrong server.
	if c.Server != was.Server {
		if err := s.Store.SealSetting(ctx, tokenKey, ""); err != nil {
			return View{}, err
		}
	}
	if err := s.Store.SetSetting(ctx, settingKey, string(domain.MustJSON(c))); err != nil {
		return View{}, err
	}
	if in.Token != nil {
		if err := s.Store.SealSetting(ctx, tokenKey, token); err != nil {
			return View{}, err
		}
	}
	s.problem = "" // of the settings before
	return s.view(ctx, c)
}

// Test sends one message now, also while an app is in use.
func (s *Service) Test(ctx context.Context) (View, error) {
	t, err := s.target(ctx)
	if err != nil {
		return View{}, err
	}
	if t.Topic == "" {
		return View{}, httpx.Invalid("Turn on notifications through ntfy first.", "")
	}
	err = s.post(ctx, t, message{Title: "Acorn", Message: "This is a test. Notifications of your bots arrive here.", Click: "acorn://inbox"})
	s.note(t, err)
	if err != nil {
		return View{}, httpx.Invalid(err.Error(), "")
	}
	return s.Get(ctx)
}

// note keeps why a message did not get out, for the settings page. It says
// nothing about settings that were changed since.
func (s *Service) note(t target, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if t.change != s.changes {
		return
	}
	s.problem = ""
	if err != nil {
		s.problem = err.Error()
	}
}

func (s *Service) changed(t target) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return t.change != s.changes
}

// Run sends the news until ctx ends.
func (s *Service) Run(ctx context.Context) {
	var sender sync.WaitGroup
	defer sender.Wait()
	sender.Go(func() { s.send(ctx) })
	for ctx.Err() == nil {
		s.follow(ctx)
		// Too slow for the bus: start again with what comes now.
		select {
		case <-ctx.Done():
		case <-time.After(200 * time.Millisecond):
		}
	}
}

func (s *Service) follow(ctx context.Context) {
	sub, _, _, _ := s.Bus.Subscribe(0, 4096)
	defer sub.Close()
	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-sub.C:
			if !ok {
				return
			}
			s.handle(ctx, ev)
		}
	}
}

func (s *Service) handle(ctx context.Context, ev events.Event) {
	defer func() {
		if v := recover(); v != nil {
			s.Log.Error("ntfy: event handler panicked", "type", ev.Type, "panic", v)
		}
	}()
	// The policy follows the turns also while this is off, so that it knows
	// them when it is turned on.
	n, ok := s.policy.news(ctx, s.Store, ev)
	if !ok {
		return
	}
	t, err := s.target(ctx)
	if err != nil {
		s.Log.Error("ntfy: message not sent", "err", err)
		return
	}
	if !t.Enabled || t.Topic == "" || !t.wants(n.kind) || n.chat != "" && s.Muted(ctx, n.chat) || s.AppOnline(ctx) {
		return
	}
	// Sending can take a while; keep the event stream moving.
	select {
	case s.queue <- letter{to: t, at: time.Now(), message: s.message(ctx, t.Settings, n)}:
	default:
		s.Log.Warn("ntfy: message not sent, because too many wait for the server")
	}
}

func (c Settings) wants(k kind) bool {
	switch k {
	case kindApproval, kindQuestion, kindSecret:
		return c.Approvals
	case kindAnswer:
		return c.Answers
	case kindNote:
		return c.Notes
	}
	return c.Errors
}

func (s *Service) message(ctx context.Context, c Settings, n news) message {
	m := message{Title: "Acorn", Message: n.private(), Click: n.link}
	if c.FullText {
		m.Title, m.Message = domain.Truncate(s.Scrub(ctx, n.title), 200), domain.Truncate(s.Scrub(ctx, n.body), 1000)
		if strings.TrimSpace(m.Message) == "" {
			m.Message = n.private() // ntfy writes "triggered" for an empty one
		}
	}
	if n.kind != kindAnswer && n.kind != kindNote {
		m.Priority = 4 // high: a bot waits, or stopped
	}
	return m
}

// send sends the messages one after the other until ctx ends.
func (s *Service) send(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case l := <-s.queue:
			s.deliver(ctx, l)
		}
	}
}

// tries are the waits before each try: a server is often away only for a moment.
var tries = []time.Duration{0, 5 * time.Second, time.Minute}

func (s *Service) deliver(ctx context.Context, l letter) {
	// Others waited in front of it until the server was back.
	if time.Since(l.at) > maxAge {
		s.Log.Warn("ntfy: message not sent, because it is old")
		return
	}
	var err error
	for _, wait := range tries {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		if s.changed(l.to) { // to another server perhaps, or off
			return
		}
		err = s.post(ctx, l.to, l.message)
		var again *errAgain
		if !errors.As(err, &again) {
			break
		}
	}
	if ctx.Err() != nil {
		return
	}
	if err != nil {
		s.Log.Warn("ntfy: message not sent", "err", err)
	}
	s.note(l.to, err)
}

// message is the JSON form of a message, https://docs.ntfy.sh/publish/#publish-as-json.
type message struct {
	Topic    string `json:"topic"`
	Title    string `json:"title"`
	Message  string `json:"message"`
	Click    string `json:"click,omitempty"`
	Priority int    `json:"priority,omitempty"`
}

// errAgain is a failure that may be over in a minute.
type errAgain struct{ text string }

func (e *errAgain) Error() string { return e.text }

func (s *Service) post(ctx context.Context, t target, m message) error {
	m.Topic = t.Topic
	// The slash: a server below a path ("https://example.com/ntfy") answers
	// the bare path with a redirect.
	req, err := http.NewRequestWithContext(ctx, "POST", t.Server+"/", bytes.NewReader(domain.MustJSON(m)))
	if err != nil {
		return errors.New("The address of the server is not valid.")
	}
	req.Header.Set("Content-Type", "application/json")
	if t.tokenErr != nil {
		return errors.New("The token cannot be read. Enter it again.")
	}
	if t.token != "" {
		req.Header.Set("Authorization", "Bearer "+t.token)
	}
	res, err := s.http.Do(req)
	if err != nil {
		if errors.Is(err, ownserver.ErrPlain) || errors.Is(err, ownserver.ErrBlocked) {
			return errors.New(ownserver.Explain(err))
		}
		return &errAgain{ownserver.Explain(err)}
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	switch {
	case res.StatusCode == 200:
		// A web page also answers 200. ntfy sends the message back.
		var back struct {
			ID    string `json:"id"`
			Event string `json:"event"`
		}
		if json.Unmarshal(raw, &back) != nil || back.ID == "" || back.Event != "message" {
			return errors.New("There is no ntfy server at this address.")
		}
		return nil
	case res.StatusCode == 401 || res.StatusCode == 403:
		if t.token == "" {
			return errors.New("The ntfy server does not let Acorn write to this topic. Enter an access token, or use another topic.")
		}
		return errors.New("The ntfy server does not accept the token for this topic.")
	case res.StatusCode == 429:
		return errors.New("The ntfy server takes no more messages for now: its limit is used up. ntfy.sh allows 250 a day.")
	case res.StatusCode >= 500:
		return &errAgain{fmt.Sprintf("The ntfy server has a problem of its own (error %d).", res.StatusCode)}
	case res.StatusCode >= 300 && res.StatusCode < 400:
		return errors.New("The server sends Acorn to another address. Enter the address where your ntfy server really is.")
	}
	return fmt.Errorf("The ntfy server refused the message (error %d).", res.StatusCode)
}
