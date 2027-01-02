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
	"slices"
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

const DefaultServer = "https://ntfy.sh"

const (
	settingKey = "ntfy"
	tokenKey   = "ntfy_token"
)

type Settings struct {
	Enabled   bool   `json:"enabled"`
	Server    string `json:"server"`
	Topic     string `json:"topic"`
	FullText  bool   `json:"fullText"`
	Approvals bool   `json:"approvals"`
	Answers   bool   `json:"answers"`
	Notes     bool   `json:"notes"`
	Errors    bool   `json:"errors"`
}

type View struct {
	Settings
	HasToken     bool    `json:"hasToken"`
	SubscribeURL string  `json:"subscribeUrl"`
	Problem      *string `json:"problem"`
}

type Input struct {
	Enabled   *bool   `json:"enabled"`
	Server    *string `json:"server"`
	Topic     *string `json:"topic"`
	Token     *string `json:"token"`
	FullText  *bool   `json:"fullText"`
	Approvals *bool   `json:"approvals"`
	Answers   *bool   `json:"answers"`
	Notes     *bool   `json:"notes"`
	Errors    *bool   `json:"errors"`
}

type Deps struct {
	Store     *store.Store
	Bus       *events.Bus
	Log       *slog.Logger
	AppOnline func(ctx context.Context) bool
	Muted     func(ctx context.Context, chatID string) bool
	Scrub     func(ctx context.Context, text string) string
}

type Service struct {
	Deps
	http   *http.Client
	policy policy
	queue  chan letter

	mu      sync.Mutex
	changes int
	problem string

	keptMu    sync.Mutex
	kept      []kept
	toldLate  map[string]time.Time
	started   time.Time
	goneSince time.Time
}

type target struct {
	Settings
	token    string
	tokenErr error
	change   int
}

type letter struct {
	to target
	at time.Time
	message
	news     []news
	wasKept  bool
	reminder bool
}

const maxQueue = 100

func New(d Deps) *Service {
	deps.Check("ntfy", d, "Log")
	if d.Log == nil {
		d.Log = slog.Default()
	}
	return &Service{Deps: d, http: ownserver.Client(20 * time.Second), queue: make(chan letter, maxQueue), toldLate: map[string]time.Time{}}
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

func (s *Service) viewLocked(ctx context.Context, c Settings) (View, error) {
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

func (s *Service) Get(ctx context.Context) (View, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, err := s.settings(ctx)
	if err != nil {
		return View{}, err
	}
	return s.viewLocked(ctx, c)
}

var topicForm = regexp.MustCompile(`^[-_A-Za-z0-9]{1,64}$`)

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
	s.problem = ""
	return s.viewLocked(ctx, c)
}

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

func (s *Service) Run(ctx context.Context) {
	s.loadKept(ctx)
	var sender sync.WaitGroup
	defer sender.Wait()
	sender.Go(func() { s.send(ctx) })
	for ctx.Err() == nil {
		s.follow(ctx)
		select {
		case <-ctx.Done():
		case <-time.After(200 * time.Millisecond):
		}
	}
}

func (s *Service) follow(ctx context.Context) {
	sub, _, _, _ := s.Bus.Subscribe(0, 4096)
	defer sub.Close()
	look := time.NewTicker(lookEvery)
	defer look.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-look.C:
			s.sendKeptWhenGone(ctx)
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
	n, ok := s.policy.news(ctx, s.Store, ev)
	if !ok {
		return
	}
	t, err := s.target(ctx)
	if err != nil {
		s.Log.Error("ntfy: message not sent", "err", err)
		return
	}
	if !s.mayTell(ctx, t, n) || s.keepIfInUse(ctx, n) {
		return
	}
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
			m.Message = n.private()
		}
	}
	m.Priority = priority(n.kind)
	return m
}

func priority(k kind) int {
	if k == kindAnswer || k == kindNote {
		return 0
	}
	return 4
}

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

var tries = []time.Duration{0, 5 * time.Second, time.Minute}

func (s *Service) deliver(ctx context.Context, l letter) {
	if time.Since(l.at) > maxAge {
		s.markKept(ctx, l, keptWaits)
		if !l.wasKept {
			s.Log.Warn("ntfy: message not sent, because it is old")
		}
		return
	}
	var err error
	for _, wait := range tries {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		if s.changed(l.to) {
			s.markKept(ctx, l, keptWaits)
			return
		}
		if l.news != nil {
			left := slices.DeleteFunc(slices.Clone(l.news), func(n news) bool { return !s.stillWaits(ctx, n.ref) })
			if len(left) == 0 {
				s.dropKept(ctx, l, false)
				return
			}
			l.message = s.messageAbout(ctx, l.to.Settings, left, l.reminder)
		}
		s.markKept(ctx, l, keptPosting)
		err = s.post(ctx, l.to, l.message)
		var again *errAgain
		if !errors.As(err, &again) {
			break
		}
		if ctx.Err() == nil {
			s.markKept(ctx, l, keptQueued)
		}
	}
	if ctx.Err() != nil {
		return
	}
	s.dropKept(ctx, l, err == nil)
	if err != nil {
		s.Log.Warn("ntfy: message not sent", "err", err)
	}
	s.note(l.to, err)
}

type message struct {
	Topic    string `json:"topic"`
	Title    string `json:"title"`
	Message  string `json:"message"`
	Click    string `json:"click,omitempty"`
	Priority int    `json:"priority,omitempty"`
}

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
