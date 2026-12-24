// Package channels lets people reach Acorn bots from outside the Acorn
// apps. A channel is one adapter instance (a Telegram bot, an email
// mailbox) tied to one Acorn bot. Messages that come in become user
// messages in that bot's thread, marked with their source; what goes back
// out (answers, approval cards, notifications) is driven by bus events.
//
// Adapters implement the small runner interface below; the service keeps
// their configuration in the settings table ("channel:<id>"), starts one
// runner goroutine per enabled channel and fans bus events out to them.
package channels

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"acorn/internal/approvals"
	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/events"
	"acorn/internal/features"
	"acorn/internal/files"
	"acorn/internal/store"
)

// Channel kinds.
const (
	KindTelegram = "telegram"
	KindEmail    = "email"
)

// Channel states.
const (
	StateConnected   = "connected"
	StateConnecting  = "connecting"
	StateNeedsLink   = "needs_link"   // Telegram: no chat linked yet
	StateNeedsSignIn = "needs_signin" // email: the stored sign-in no longer works
	StateError       = "error"
	StateOff         = "off"
)

// Status is the live state of a channel.
type Status struct {
	State         string     `json:"state"`
	Message       *string    `json:"message"`
	LastMessageAt *time.Time `json:"lastMessageAt"`
	CheckedAt     *time.Time `json:"checkedAt"`
}

// Channel is the public view of a channel (GET /api/channels).
type Channel struct {
	ID        string        `json:"id"`
	Kind      string        `json:"kind"`
	Name      string        `json:"name"`
	BotID     string        `json:"botId"`
	Enabled   bool          `json:"enabled"`
	Status    Status        `json:"status"`
	Telegram  *TelegramInfo `json:"telegram,omitempty"`
	Email     *EmailInfo    `json:"email,omitempty"`
	CreatedAt time.Time     `json:"createdAt"`
	UpdatedAt time.Time     `json:"updatedAt"`
}

// Engine is what the channels need from the bot engine.
type Engine interface {
	SendUserMessage(ctx context.Context, botID string, m engine.MessageInput) (domain.Item, error)
	Cancel(ctx context.Context, botID string) bool
	CurrentTurn(botID string) string
	Tasks(ctx context.Context, f store.TaskFilter) ([]domain.Task, error)
	StopTasks(ctx context.Context, f store.TaskFilter, by string) (int, error)
}

// Deps are the services the channels use.
type Deps struct {
	Store     *store.Store
	Bus       *events.Bus
	Engine    Engine
	Approvals *approvals.Service
	Files     *files.Manager
	Log       *slog.Logger
	// HTTP is used for Telegram and Zoho calls (tests point it anywhere).
	HTTP *http.Client
	// TelegramURL overrides https://api.telegram.org (tests).
	TelegramURL string
	// AppOnline reports whether an Acorn app is connected and in use. Then
	// only answers to Telegram messages go to Telegram, silently.
	AppOnline func(ctx context.Context) bool
	// Now returns the current time (tests).
	Now func() time.Time
}

// record is what is stored for a channel.
type record struct {
	ID        string    `json:"id"`
	Kind      string    `json:"kind"`
	Name      string    `json:"name"`
	BotID     string    `json:"botId"`
	Enabled   bool      `json:"enabled"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
	// OwnedSecrets are vault secrets this channel created from pasted
	// values; they are removed with the channel.
	OwnedSecrets  []string     `json:"ownedSecrets,omitempty"`
	LastMessageAt *time.Time   `json:"lastMessageAt,omitempty"`
	Telegram      *tgConfig    `json:"telegram,omitempty"`
	Email         *emailConfig `json:"email,omitempty"`
}

const settingPrefix = "channel:"

// Service owns the channels.
type Service struct {
	Deps

	mu      sync.Mutex
	recs    map[string]*record
	status  map[string]Status
	runners map[string]*runner
	ctx     context.Context
	started bool

	tg *tgState // shared state of Telegram adapters (turns, refusals)

	cardsMu sync.Mutex // the "chanappr:" settings
}

// runner is a running adapter goroutine.
type runner struct {
	cancel context.CancelFunc
	kick   chan struct{} // "check now"
	done   chan struct{}
}

// New returns a service. Call Start to run the channels.
func New(d Deps) *Service {
	if d.Log == nil {
		d.Log = slog.Default()
	}
	if d.HTTP == nil {
		d.HTTP = &http.Client{Timeout: 90 * time.Second}
	}
	if d.TelegramURL == "" {
		d.TelegramURL = "https://api.telegram.org"
	}
	if d.Now == nil {
		d.Now = func() time.Time { return time.Now().UTC() }
	}
	if d.AppOnline == nil {
		d.AppOnline = func(context.Context) bool { return false }
	}
	return &Service{Deps: d, recs: map[string]*record{}, status: map[string]Status{}, runners: map[string]*runner{},
		tg: newTGState()}
}

// Start loads the channels, starts their runners and follows bus events
// until ctx ends.
func (s *Service) Start(ctx context.Context) error {
	if err := s.load(ctx); err != nil {
		return err
	}
	s.mu.Lock()
	s.ctx = ctx
	s.started = true
	ids := make([]string, 0, len(s.recs))
	for id := range s.recs {
		ids = append(ids, id)
	}
	s.mu.Unlock()
	for _, id := range ids {
		s.restart(id)
	}
	go s.follow(ctx)
	go s.sweepApprovalCards(ctx)
	return nil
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
		if err := json.Unmarshal([]byte(v), &r); err != nil || r.ID == "" {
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
	c.OwnedSecrets = append([]string(nil), r.OwnedSecrets...)
	if r.Telegram != nil {
		t := *r.Telegram
		t.Chats = append([]linkedChat(nil), r.Telegram.Chats...)
		c.Telegram = &t
	}
	if r.Email != nil {
		e := *r.Email
		e.BotAddresses = append([]string(nil), r.Email.BotAddresses...)
		e.AllowedSenders = append([]string(nil), r.Email.AllowedSenders...)
		e.Seen = append([]string(nil), r.Email.Seen...)
		c.Email = &e
	}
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

// save stores r (a new or changed channel) and publishes it.
func (s *Service) save(ctx context.Context, r record) error {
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

// update changes a stored record in place (runner state such as offsets).
// fn returns false to skip saving. It does not publish unless pub is set.
func (s *Service) update(ctx context.Context, id string, pub bool, fn func(r *record) bool) (record, error) {
	s.mu.Lock()
	cur, ok := s.recs[id]
	if !ok {
		s.mu.Unlock()
		return record{}, store.ErrNotFound
	}
	r := cur.clone()
	if !fn(&r) {
		s.mu.Unlock()
		return r, nil
	}
	b, err := json.Marshal(r)
	if err != nil {
		s.mu.Unlock()
		return r, err
	}
	if err := s.Store.SetSetting(ctx, settingPrefix+r.ID, string(b)); err != nil {
		s.mu.Unlock()
		return r, err
	}
	c := r.clone()
	s.recs[id] = &c
	s.mu.Unlock()
	if pub {
		s.publish(id)
	}
	return r, nil
}

// setStatus records the live state of a channel and publishes the change.
func (s *Service) setStatus(id, state, message string) {
	now := s.Now()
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
	now := s.Now()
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
	switch r.Kind {
	case KindTelegram:
		c.Telegram = r.Telegram.info(s.Now())
	case KindEmail:
		c.Email = r.Email.info()
	}
	return c
}

// --- runners ---

// restart stops the runner of a channel and starts a new one when the
// channel is enabled.
func (s *Service) restart(id string) {
	s.mu.Lock()
	if old := s.runners[id]; old != nil {
		old.cancel()
		delete(s.runners, id)
	}
	r, ok := s.recs[id]
	if !ok || !s.started {
		s.mu.Unlock()
		return
	}
	if !r.Enabled || !s.featureOn() {
		s.mu.Unlock()
		s.setStatus(id, StateOff, "")
		return
	}
	ctx, cancel := context.WithCancel(s.ctx)
	run := &runner{cancel: cancel, kick: make(chan struct{}, 1), done: make(chan struct{})}
	s.runners[id] = run
	kind := r.Kind
	s.mu.Unlock()
	s.setStatus(id, StateConnecting, "")
	go func() {
		defer close(run.done)
		switch kind {
		case KindTelegram:
			s.runTelegram(ctx, id, run.kick)
		case KindEmail:
			s.runEmail(ctx, id, run.kick)
		}
	}()
}

// featureOn reports whether the user has channels turned on.
func (s *Service) featureOn() bool {
	return features.On(context.Background(), s.Store, features.Channels)
}

// FeatureChanged starts or stops all channels after the feature was switched.
func (s *Service) FeatureChanged() {
	s.mu.Lock()
	ids := slices.Collect(maps.Keys(s.recs))
	s.mu.Unlock()
	for _, id := range ids {
		s.restart(id)
	}
}

// stop ends the runner of a channel and waits a moment for it.
func (s *Service) stop(id string) {
	s.mu.Lock()
	run := s.runners[id]
	delete(s.runners, id)
	s.mu.Unlock()
	if run != nil {
		run.cancel()
		select {
		case <-run.done:
		case <-time.After(5 * time.Second):
		}
	}
}

// kick asks a runner to check now.
func (s *Service) kick(id string) bool {
	s.mu.Lock()
	run := s.runners[id]
	s.mu.Unlock()
	if run == nil {
		return false
	}
	select {
	case run.kick <- struct{}{}:
	default:
	}
	return true
}

// sleep waits d, a kick or the end of ctx. It reports false when ctx ended.
func sleep(ctx context.Context, d time.Duration, kick <-chan struct{}) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-kick:
		return true
	case <-t.C:
		return true
	}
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

// --- secrets ---

var secretName = regexp.MustCompile(`^[A-Z][A-Z0-9_]*$`)

// secretValue reads a vault secret without counting a bot use.
func (s *Service) secretValue(ctx context.Context, name string) (string, error) {
	if name == "" {
		return "", errors.New("no secret is set")
	}
	v, err := s.Store.SecretValue(ctx, name, time.Time{})
	if errors.Is(err, store.ErrNotFound) {
		return "", fmt.Errorf("the secret %s is not in the vault", name)
	}
	return v, err
}

// storeSecret puts a pasted value into the vault under a free name based on
// base. No bot may use it (botIds []). It returns the name.
func (s *Service) storeSecret(ctx context.Context, base, label, value string) (string, error) {
	now := domain.Now()
	for i := 1; i < 100; i++ {
		name := base
		if i > 1 {
			name = fmt.Sprintf("%s_%d", base, i)
		}
		x := domain.Secret{ID: domain.NewID(), Name: name, Label: label,
			Description: "Used by an Acorn channel. No bot can read it.", BotIDs: []string{}, CreatedAt: now, UpdatedAt: now}
		err := s.Store.CreateSecret(ctx, x, value)
		if errors.Is(err, store.ErrConflict) {
			continue
		}
		if err != nil {
			return "", err
		}
		return name, nil
	}
	return "", errors.New("no free secret name")
}

// replaceSecret changes the value of a secret the channel owns, or stores a
// new one.
func (s *Service) replaceSecret(ctx context.Context, r *record, current, base, label, value string) (string, error) {
	if current != "" && contains(r.OwnedSecrets, current) {
		if x, err := s.Store.Secret(ctx, current); err == nil {
			x.UpdatedAt = domain.Now()
			if err := s.Store.UpdateSecret(ctx, x, &value); err != nil {
				return "", err
			}
			return current, nil
		}
	}
	name, err := s.storeSecret(ctx, base, label, value)
	if err != nil {
		return "", err
	}
	r.OwnedSecrets = append(r.OwnedSecrets, name)
	return name, nil
}

// checkSecretRef makes sure a named secret exists.
func (s *Service) checkSecretRef(ctx context.Context, name string) (string, error) {
	name = strings.TrimSpace(name)
	x, err := s.Store.Secret(ctx, name)
	if err != nil {
		return "", invalid(fmt.Sprintf("There is no secret named %s in the vault.", name), "Check the name under Settings › Secrets, or paste the value instead.")
	}
	return x.Name, nil
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// randomCode returns n lowercase letters and digits.
func randomCode(n int) string {
	const alphabet = "abcdefghijkmnpqrstuvwxyz23456789"
	b := make([]byte, n)
	_, _ = rand.Read(b)
	for i := range b {
		b[i] = alphabet[int(b[i])%len(alphabet)]
	}
	return string(b)
}
