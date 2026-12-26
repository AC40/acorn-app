// Package channels lets people reach Acorn bots from outside the Acorn
// apps. A channel is one adapter instance (a Telegram bot, an email
// mailbox) tied to one Acorn bot. Messages that come in become user
// messages in that bot's thread, marked with their source; what goes back
// out (answers, approval cards, notifications) is driven by bus events.
//
// The service keeps the configuration of a channel in the settings table
// ("channel:<id>") and runs one goroutine per enabled channel, which reads
// what comes in.
package channels

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"sort"
	"sync"
	"time"

	"acorn/internal/approvals"
	"acorn/internal/deps"
	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/events"
	"acorn/internal/features"
	"acorn/internal/files"
	"acorn/internal/mailaccounts"
	"acorn/internal/store"
)

// State is how a channel is doing.
type State string

const (
	StateConnected   State = "connected"
	StateConnecting  State = "connecting"
	StateNeedsLink   State = "needs_link"   // Telegram, Slack: no chat linked yet
	StateNeedsSignIn State = "needs_signin" // email: the stored sign-in no longer works
	StateError       State = "error"
	StateOff         State = "off"
)

// Status is the live state of a channel.
type Status struct {
	State         State      `json:"state"`
	Message       *string    `json:"message"`
	LastMessageAt *time.Time `json:"lastMessageAt"`
	CheckedAt     *time.Time `json:"checkedAt"`
}

// Channel is the public view of a channel (GET /api/channels).
type Channel struct {
	ID        string             `json:"id"`
	Kind      domain.ChannelKind `json:"kind"`
	Name      string             `json:"name"`
	BotID     string             `json:"botId"`
	Enabled   bool               `json:"enabled"`
	Status    Status             `json:"status"`
	Telegram  *TelegramInfo      `json:"telegram,omitempty"`
	Email     *EmailInfo         `json:"email,omitempty"`
	Slack     *SlackInfo         `json:"slack,omitempty"`
	CreatedAt time.Time          `json:"createdAt"`
	UpdatedAt time.Time          `json:"updatedAt"`
}

// Deps are the services the channels use.
type Deps struct {
	Store     *store.Store
	Bus       *events.Bus
	Engine    *engine.Engine
	Approvals *approvals.Service
	Files     *files.Manager
	Log       *slog.Logger
	// TelegramURL overrides https://api.telegram.org (tests).
	TelegramURL string
	// SlackURL overrides https://slack.com/api (tests).
	SlackURL string
	// AppOnline reports whether an Acorn app is connected and in use. Then
	// only answers to messages of a chat go to that chat, in Telegram silently.
	AppOnline func(ctx context.Context) bool
	// Mail are the mail accounts of the user (package mailaccounts).
	Mail *mailaccounts.Service
}

// record is what is stored for a channel. It has the part of its kind (part).
type record struct {
	ID        string             `json:"id"`
	Kind      domain.ChannelKind `json:"kind"`
	Name      string             `json:"name"`
	BotID     string             `json:"botId"`
	Enabled   bool               `json:"enabled"`
	CreatedAt time.Time          `json:"createdAt"`
	UpdatedAt time.Time          `json:"updatedAt"`
	// OwnedSecrets are vault secrets this channel created from pasted
	// values; they are removed with the channel.
	OwnedSecrets  []string     `json:"ownedSecrets,omitempty"`
	LastMessageAt *time.Time   `json:"lastMessageAt,omitempty"`
	Telegram      *tgConfig    `json:"telegram,omitempty"`
	Email         *emailConfig `json:"email,omitempty"`
	Slack         *slackConfig `json:"slack,omitempty"`
}

// part is what a channel has and does because of its kind.
type part interface {
	// title is the name of a new channel.
	title() string
	// show adds the part to the public view.
	show(c *Channel)
	// check tries what in says about the credentials and the chat or mailbox.
	// It may change the part, which is a copy.
	check(ctx context.Context, s *Service, id string, in Input) (setup, error)
	// run takes what comes in until ctx ends.
	run(ctx context.Context, s *Service, id string, kick <-chan struct{})
	// test tries the channel for the user, and says how it went.
	test(ctx context.Context, s *Service, r record) (ok bool, message string)
}

// part is the part of the record's kind (nil: there is none).
func (r *record) part() part {
	switch {
	case r.Kind == domain.SourceTelegram && r.Telegram != nil:
		return r.Telegram
	case r.Kind == domain.SourceEmail && r.Email != nil:
		return r.Email
	case r.Kind == domain.SourceSlack && r.Slack != nil:
		return r.Slack
	}
	return nil
}

const settingPrefix = "channel:"

// Service owns the channels.
type Service struct {
	Deps
	http *http.Client

	// ctx ends when the server stops: nothing new begins. work ends a moment
	// later (Close), so that what has begun can be finished.
	ctx, work    context.Context
	cancel, drop context.CancelFunc
	wg           sync.WaitGroup // every goroutine of the service

	mu      sync.Mutex
	recs    map[string]*record
	status  map[string]Status
	runners map[string]*runner
	mail    map[string]*mailState
	started bool

	turns     map[string][]chatTurn  // turn id → channels that follow it
	refused   map[string]time.Time   // the last answer to a stranger
	cardLocks map[string]*sync.Mutex // by channel, see cardLock

	jobsMu sync.Mutex
	jobs   map[string][]func(context.Context) // what waits behind a running job, by key

	cardsMu sync.Mutex // the "chanappr:" settings
}

// runner is a running adapter goroutine.
type runner struct {
	cancel context.CancelFunc
	done   chan struct{}
	kick   chan struct{} // a mail channel looks at once
}

// New returns a service. Call Start to run the channels.
func New(d Deps) *Service {
	deps.Check("channels", d)
	if d.TelegramURL == "" {
		d.TelegramURL = "https://api.telegram.org"
	}
	if d.SlackURL == "" {
		d.SlackURL = "https://slack.com/api"
	}
	s := &Service{Deps: d, http: &http.Client{Timeout: 2 * time.Minute}, recs: map[string]*record{}, status: map[string]Status{},
		runners: map[string]*runner{}, mail: map[string]*mailState{}, jobs: map[string][]func(context.Context){},
		turns: map[string][]chatTurn{}, refused: map[string]time.Time{}, cardLocks: map[string]*sync.Mutex{}}
	s.ctx, s.cancel = context.WithCancel(context.Background())
	s.work, s.drop = context.WithCancel(context.Background())
	return s
}

// Start loads the channels, starts their runners and follows bus events
// until ctx ends or Close is called.
func (s *Service) Start(ctx context.Context) error {
	if err := s.load(ctx); err != nil {
		return err
	}
	context.AfterFunc(ctx, s.cancel)
	sub, _, last, _ := s.Bus.Subscribe(0, followBuffer)
	s.mu.Lock()
	s.started = true
	s.mu.Unlock()
	s.restartAll()
	s.wg.Go(func() { s.follow(sub, last) })
	s.wg.Go(s.sweepApprovalCards)
	return nil
}

// closeWait is how long Close waits for messages that are on their way.
const closeWait = 5 * time.Second

// Close stops the channels. The store must stay open until it returns.
func (s *Service) Close() {
	s.cancel()
	giveUp := time.AfterFunc(closeWait, s.drop)
	defer giveUp.Stop()
	s.wg.Wait()
}

// inOrder runs job in the background, behind the jobs with the same key that
// are not done yet. Sending can take a while: the event stream must not wait
// for it, and two messages to a chat must not overtake each other.
func (s *Service) inOrder(key string, job func(ctx context.Context)) {
	s.jobsMu.Lock()
	defer s.jobsMu.Unlock()
	waiting, busy := s.jobs[key]
	s.jobs[key] = append(waiting, job)
	if !busy {
		s.wg.Go(func() { s.runJobs(key) })
	}
}

func (s *Service) runJobs(key string) {
	for {
		s.jobsMu.Lock()
		jobs := s.jobs[key]
		if len(jobs) == 0 {
			delete(s.jobs, key)
			s.jobsMu.Unlock()
			return
		}
		s.jobs[key] = jobs[1:]
		s.jobsMu.Unlock()
		jobs[0](s.work)
	}
}

func (s *Service) load(ctx context.Context) error {
	all, err := s.Store.SettingsWithPrefix(ctx, settingPrefix)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, v := range all {
		var r record
		if err := json.Unmarshal([]byte(v), &r); err != nil || r.ID == "" || r.part() == nil {
			s.Log.Warn("channels: unreadable record", "key", k, "err", err)
			continue
		}
		s.recs[r.ID] = &r
	}
	return nil
}

// --- records ---

func (s *Service) get(id string) (record, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.recs[id]
	if !ok {
		return record{}, false
	}
	return r.clone(), true
}

func (r *record) clone() record {
	c := *r
	c.OwnedSecrets = slices.Clone(r.OwnedSecrets)
	c.Telegram, c.Email, c.Slack = r.Telegram.clone(), r.Email.clone(), r.Slack.clone()
	return c
}

// all returns copies of every record, oldest first.
func (s *Service) all() []record {
	s.mu.Lock()
	out := make([]record, 0, len(s.recs))
	for _, r := range s.recs {
		out = append(out, r.clone())
	}
	s.mu.Unlock()
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out
}

// add stores a new channel and publishes it.
func (s *Service) add(ctx context.Context, r record) error {
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	if err := s.Store.SetSetting(ctx, settingPrefix+r.ID, string(b)); err != nil {
		return err
	}
	s.mu.Lock()
	c := r.clone()
	s.recs[r.ID] = &c
	s.mu.Unlock()
	s.publish(r.ID)
	return nil
}

// update changes a stored record in place. fn returns false to skip saving.
// It does not publish unless pub is set. When the change cannot be saved, the
// record stays as it was.
func (s *Service) update(ctx context.Context, id string, pub bool, fn func(r *record) bool) (record, error) {
	r, changed, err := s.change(ctx, id, fn)
	if err == nil && changed && pub {
		s.publish(id)
	}
	return r, err
}

func (s *Service) change(ctx context.Context, id string, fn func(r *record) bool) (r record, changed bool, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, ok := s.recs[id]
	if !ok {
		return record{}, false, store.ErrNotFound
	}
	r = cur.clone()
	if !fn(&r) {
		return r, false, nil
	}
	b, err := json.Marshal(r)
	if err != nil {
		return r, false, err
	}
	if err := s.Store.SetSetting(ctx, settingPrefix+id, string(b)); err != nil {
		return r, false, err
	}
	c := r.clone()
	s.recs[id] = &c
	return r, true, nil
}

// setStatus records the live state of a channel and publishes the change.
func (s *Service) setStatus(id string, state State, message string) {
	now := domain.Now()
	s.mu.Lock()
	old, had := s.status[id]
	st := Status{State: state, CheckedAt: &now}
	if message != "" {
		st.Message = &message
	}
	s.status[id] = st
	_, exists := s.recs[id]
	s.mu.Unlock()
	if !exists {
		return
	}
	if had && old.State == st.State && domain.Deref(old.Message) == domain.Deref(st.Message) {
		return // only the check time moved
	}
	s.publish(id)
}

// touched records the time of the last message through a channel.
func (s *Service) touched(ctx context.Context, id string) {
	now := domain.Now()
	_, _ = s.update(ctx, id, true, func(r *record) bool { r.LastMessageAt = &now; return true })
}

func (s *Service) publish(id string) {
	if c, ok := s.View(id); ok {
		s.Bus.Publish(TypeChannelUpdated, c)
	}
}

// Event types of channels (WebSocket).
const (
	TypeChannelUpdated = "channel.updated"
	TypeChannelDeleted = "channel.deleted"
)

// View returns the public view of a channel.
func (s *Service) View(id string) (Channel, bool) {
	r, ok := s.get(id)
	if !ok {
		return Channel{}, false
	}
	return s.view(r), true
}

// List returns every channel.
func (s *Service) List() []Channel {
	recs := s.all()
	out := make([]Channel, 0, len(recs))
	for _, r := range recs {
		out = append(out, s.view(r))
	}
	return out
}

func (s *Service) view(r record) Channel {
	s.mu.Lock()
	st, ok := s.status[r.ID]
	s.mu.Unlock()
	if !ok {
		st = Status{State: StateConnecting}
	}
	if !r.Enabled || !s.featureOn() {
		st = Status{State: StateOff, CheckedAt: st.CheckedAt}
	}
	st.LastMessageAt = r.LastMessageAt
	c := Channel{ID: r.ID, Kind: r.Kind, Name: r.Name, BotID: r.BotID, Enabled: r.Enabled, Status: st,
		CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt}
	r.part().show(&c)
	return c
}

// --- runners ---

const botGone = "The bot this channel delivered to was deleted. Pick another bot."

// restart stops the runner of a channel and starts a new one when the
// channel can work.
func (s *Service) restart(id string) {
	s.mu.Lock()
	old := s.runners[id]
	if old != nil {
		old.cancel()
		delete(s.runners, id)
	}
	r, ok := s.recs[id]
	if !ok || !s.started || s.ctx.Err() != nil {
		s.mu.Unlock()
		return
	}
	if !r.Enabled || !s.featureOn() {
		s.mu.Unlock()
		s.setStatus(id, StateOff, "")
		return
	}
	if s.botDeleted(s.ctx, r.BotID) {
		s.mu.Unlock()
		s.setStatus(id, StateError, botGone)
		return
	}
	ctx, cancel := context.WithCancel(s.ctx)
	run := &runner{cancel: cancel, done: make(chan struct{}), kick: make(chan struct{}, 1)}
	s.runners[id] = run
	s.mu.Unlock()
	s.setStatus(id, StateConnecting, "")
	s.wg.Go(func() {
		defer close(run.done)
		if old != nil {
			<-old.done // two at once would take the same message twice
		}
		if r, ok := s.get(id); ok { // the old one may have written how far it read
			r.part().run(ctx, s, id, run.kick)
		}
	})
}

func (s *Service) botDeleted(ctx context.Context, botID string) bool {
	_, err := s.Store.Bot(ctx, botID)
	return errors.Is(err, store.ErrNotFound)
}

// featureOn reports whether the user has channels turned on.
func (s *Service) featureOn() bool {
	return features.On(context.Background(), s.Store, features.Channels)
}

// FeatureChanged starts or stops all channels after the feature was switched.
func (s *Service) FeatureChanged() { s.restartAll() }

func (s *Service) restartAll() {
	s.mu.Lock()
	ids := slices.Collect(maps.Keys(s.recs))
	s.mu.Unlock()
	for _, id := range ids {
		s.restart(id)
	}
}

// stop ends the runner of a channel and waits a moment for it. It stays in
// runners, so that restart can wait for one that takes longer.
func (s *Service) stop(id string) {
	s.mu.Lock()
	run := s.runners[id]
	s.mu.Unlock()
	if run != nil {
		run.cancel()
		select {
		case <-run.done:
		case <-time.After(5 * time.Second):
		}
	}
}

// kick makes a mail channel look now.
func (s *Service) kick(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if run := s.runners[id]; run != nil {
		select {
		case run.kick <- struct{}{}:
		default:
		}
	}
}

// sleep waits d. It reports false when ctx ended.
func sleep(ctx context.Context, d time.Duration) bool { return sleepOrKick(ctx, d, nil) }

// sleepOrKick waits d or for a kick. It reports false when ctx ended.
func sleepOrKick(ctx context.Context, d time.Duration, kick <-chan struct{}) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
	case <-kick:
	}
	return true
}

// backoff returns the wait after n failures in a row: 5 s doubling up to
// 15 minutes.
func backoff(n int) time.Duration {
	d := 5 * time.Second
	for i := 1; i < n && d < 15*time.Minute; i++ {
		d *= 2
	}
	if d > 15*time.Minute {
		d = 15 * time.Minute
	}
	return d
}
