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

type State string

const (
	StateConnected   State = "connected"
	StateConnecting  State = "connecting"
	StateNeedsLink   State = "needs_link"
	StateNeedsSignIn State = "needs_signin"
	StateError       State = "error"
	StateOff         State = "off"
)

type Status struct {
	State         State      `json:"state"`
	Message       *string    `json:"message"`
	LastMessageAt *time.Time `json:"lastMessageAt"`
	CheckedAt     *time.Time `json:"checkedAt"`
}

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

type Deps struct {
	Store       *store.Store
	Bus         *events.Bus
	Engine      *engine.Engine
	Approvals   *approvals.Service
	Files       *files.Manager
	Log         *slog.Logger
	TelegramURL string
	SlackURL    string
	AppOnline   func(ctx context.Context) bool
	Mail        *mailaccounts.Service
}

type record struct {
	ID            string             `json:"id"`
	Kind          domain.ChannelKind `json:"kind"`
	Name          string             `json:"name"`
	BotID         string             `json:"botId"`
	Enabled       bool               `json:"enabled"`
	CreatedAt     time.Time          `json:"createdAt"`
	UpdatedAt     time.Time          `json:"updatedAt"`
	OwnedSecrets  []string           `json:"ownedSecrets,omitempty"`
	LastMessageAt *time.Time         `json:"lastMessageAt,omitempty"`
	Telegram      *tgConfig          `json:"telegram,omitempty"`
	Email         *emailConfig       `json:"email,omitempty"`
	Slack         *slackConfig       `json:"slack,omitempty"`
}

type part interface {
	title() string
	show(c *Channel)
	check(ctx context.Context, s *Service, id string, in Input) (setup, error)
	run(ctx context.Context, s *Service, id string, kick <-chan struct{})
	test(ctx context.Context, s *Service, r record) (ok bool, message string)
}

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

type Service struct {
	Deps
	http *http.Client

	accepting, finishing context.Context
	cancel, drop         context.CancelFunc
	wg                   sync.WaitGroup

	mu      sync.Mutex
	recs    map[string]*record
	status  map[string]Status
	runners map[string]*runner
	mail    map[string]*sync.Mutex
	started bool

	turns     map[string][]chatTurn
	refused   map[string]time.Time
	cardLocks map[string]*sync.Mutex

	jobsMu sync.Mutex
	jobs   map[string][]func(context.Context)

	cards cardStore
}

type runner struct {
	cancel context.CancelFunc
	done   chan struct{}
	kick   chan struct{}
}

func New(d Deps) *Service {
	deps.Check("channels", d)
	if d.TelegramURL == "" {
		d.TelegramURL = "https://api.telegram.org"
	}
	if d.SlackURL == "" {
		d.SlackURL = "https://slack.com/api"
	}
	s := &Service{Deps: d, http: &http.Client{Timeout: 2 * time.Minute}, recs: map[string]*record{}, status: map[string]Status{},
		runners: map[string]*runner{}, mail: map[string]*sync.Mutex{}, jobs: map[string][]func(context.Context){},
		turns: map[string][]chatTurn{}, refused: map[string]time.Time{}, cardLocks: map[string]*sync.Mutex{}, cards: cardStore{settings: d.Store}}
	s.accepting, s.cancel = context.WithCancel(context.Background())
	s.finishing, s.drop = context.WithCancel(context.Background())
	return s
}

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

const closeWait = 5 * time.Second

func (s *Service) Close() {
	s.cancel()
	giveUp := time.AfterFunc(closeWait, s.drop)
	defer giveUp.Stop()
	s.wg.Wait()
}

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
		jobs[0](s.finishing)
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
		return
	}
	s.publish(id)
}

func (s *Service) touched(ctx context.Context, id string) {
	now := domain.Now()
	_, _ = s.update(ctx, id, true, func(r *record) bool { r.LastMessageAt = &now; return true })
}

func (s *Service) publish(id string) {
	if c, ok := s.View(id); ok {
		s.Bus.Publish(TypeChannelUpdated, c)
	}
}

const (
	TypeChannelUpdated = "channel.updated"
	TypeChannelDeleted = "channel.deleted"
)

func (s *Service) View(id string) (Channel, bool) {
	r, ok := s.get(id)
	if !ok {
		return Channel{}, false
	}
	return s.view(r), true
}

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

const botGone = "The bot this channel delivered to was deleted. Pick another bot."

func (s *Service) restart(id string) {
	s.mu.Lock()
	old := s.runners[id]
	if old != nil {
		old.cancel()
		delete(s.runners, id)
	}
	r, ok := s.recs[id]
	if !ok || !s.started || s.accepting.Err() != nil {
		s.mu.Unlock()
		return
	}
	if !r.Enabled || !s.featureOn() {
		s.mu.Unlock()
		s.setStatus(id, StateOff, "")
		return
	}
	if s.botDeleted(s.accepting, r.BotID) {
		s.mu.Unlock()
		s.setStatus(id, StateError, botGone)
		return
	}
	ctx, cancel := context.WithCancel(s.accepting)
	run := &runner{cancel: cancel, done: make(chan struct{}), kick: make(chan struct{}, 1)}
	s.runners[id] = run
	s.mu.Unlock()
	s.setStatus(id, StateConnecting, "")
	s.wg.Go(func() {
		defer close(run.done)
		if old != nil {
			<-old.done
		}
		if r, ok := s.get(id); ok {
			r.part().run(ctx, s, id, run.kick)
		}
	})
}

func (s *Service) botDeleted(ctx context.Context, botID string) bool {
	_, err := s.Store.Bot(ctx, botID)
	return errors.Is(err, store.ErrNotFound)
}

func (s *Service) featureOn() bool {
	return features.On(context.Background(), s.Store, features.Channels)
}

func (s *Service) FeatureChanged() { s.restartAll() }

func (s *Service) restartAll() {
	s.mu.Lock()
	ids := slices.Collect(maps.Keys(s.recs))
	s.mu.Unlock()
	for _, id := range ids {
		s.restart(id)
	}
}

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

func sleep(ctx context.Context, d time.Duration) bool { return sleepOrKick(ctx, d, nil) }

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
