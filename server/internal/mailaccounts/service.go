package mailaccounts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"time"

	"acorn/internal/approvals"
	"acorn/internal/deps"
	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/files"
	"acorn/internal/mailbox"
	"acorn/internal/store"
	"acorn/internal/tools"
	"acorn/internal/usertz"
)

const EventUpdated = "mail.updated"

const (
	settingKeepDays  = "mail_keep_days"
	settingMicrosoft = "mail_microsoft_client_id"
	settingTenant    = "mail_microsoft_tenant"
	settingTold      = "mail_told"
)

const DefaultKeepDays = 90

var KeepChoices = []int{30, 90, 180, 365}

type Notifier interface {
	Notify(ctx context.Context, botID, title, body string, itemID *string) (domain.Notification, error)
}

type Engine interface {
	Readers(ctx context.Context, call tools.Call) ([]string, error)
	TurnOf(ctx context.Context, call tools.Call) string
}

type Deps struct {
	Store     *store.Store
	Bus       events.Publisher
	Notify    Notifier
	Approvals approvals.Checker
	Engine    Engine
	Files     *files.Manager
	DataDir   string
	Log       *slog.Logger
	Hidden    func(ctx context.Context, botID string) (func(at time.Time, text string) string, error)
	Arrived   func(accountID string)
}

type Service struct {
	Deps
	Now    func() time.Time
	Finder *mailbox.Finder
	HTTP   *http.Client

	copy      *mailCopy
	ms        *microsoft
	mu        sync.Mutex
	base      context.Context
	stop      context.CancelFunc
	workers   map[string]*worker
	wg        sync.WaitGroup
	flagMu    sync.Mutex
	reserveMu sync.Mutex
	timing    timing
}

type timing struct {
	retry   []time.Duration
	signIn  []time.Duration
	slow    time.Duration
	folders time.Duration
	flags   time.Duration
	batch   int
	sent    []time.Duration
}

var normal = timing{
	retry:   []time.Duration{5 * time.Second, 15 * time.Second, 30 * time.Second, time.Minute, 2 * time.Minute, 5 * time.Minute, 10 * time.Minute},
	signIn:  []time.Duration{30 * time.Second, 3 * time.Minute},
	slow:    6 * time.Hour,
	folders: 5 * time.Minute,
	flags:   15 * time.Minute,
	batch:   25,
	sent:    []time.Duration{2 * time.Second, 8 * time.Second, 20 * time.Second},
}

func New(ctx context.Context, d Deps) (*Service, error) {
	deps.Check("mailaccounts", d, "Log")
	if d.Log == nil {
		d.Log = slog.New(slog.DiscardHandler)
	}
	c, err := openCopy(ctx, d.DataDir)
	if err != nil {
		return nil, fmt.Errorf("the local copy of mail: %w", err)
	}
	s := &Service{Deps: d, Now: func() time.Time { return time.Now().UTC() }, Finder: mailbox.NewFinder(), copy: c,
		workers: map[string]*worker{}, HTTP: &http.Client{Timeout: 30 * time.Second}, timing: normal}
	s.ms = newMicrosoft(s)
	return s, nil
}

func (s *Service) Close() {
	s.mu.Lock()
	list := s.workers
	s.workers = map[string]*worker{}
	stop := s.stop
	s.base = nil
	s.mu.Unlock()
	if stop != nil {
		stop()
	}
	for _, w := range list {
		w.cancel()
	}
	s.wg.Wait()
	s.copy.db.Close()
}

func (s *Service) Start(ctx context.Context) error {
	list, err := s.Store.MailAccounts(ctx)
	if err != nil {
		return err
	}
	ids := make([]string, 0, len(list))
	for _, a := range list {
		ids = append(ids, a.ID)
	}
	if err := s.copy.keepOnly(ctx, ids); err != nil {
		s.Log.Warn("mail: the copy could not be cleaned", "err", err)
	}
	_ = s.Store.PruneOutgoingMail(ctx, s.Now().Add(-90*24*time.Hour))
	ctx, cancel := context.WithCancel(ctx)
	s.mu.Lock()
	s.base, s.stop = ctx, cancel
	s.mu.Unlock()
	for _, a := range list {
		s.startWorker(a.ID)
	}
	if err := s.settleOutbox(ctx); err != nil {
		s.Log.Warn("mail: the outbox could not be read", "err", err)
	}
	return nil
}

func (s *Service) startWorker(id string) *worker {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.base == nil || s.base.Err() != nil {
		return nil
	}
	if w := s.workers[id]; w != nil {
		return w
	}
	w := newWorker(s, id)
	s.workers[id] = w
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		w.run()
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.workers[id] == w {
			delete(s.workers, id)
		}
	}()
	return w
}

func (s *Service) stopWorker(id string) {
	s.mu.Lock()
	w := s.workers[id]
	delete(s.workers, id)
	s.mu.Unlock()
	if w != nil {
		w.cancel()
		<-w.ended
	}
}

func (s *Service) restart(id string) {
	s.stopWorker(id)
	s.startWorker(id)
}

func (s *Service) worker(id string) *worker {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.workers[id]
}

func (s *Service) publish(ctx context.Context) {
	if ov, err := s.Overview(ctx); err == nil {
		s.Bus.Publish(EventUpdated, ov)
	}
}

func (s *Service) KeepDays(ctx context.Context) int {
	if v, err := s.Store.Setting(ctx, settingKeepDays); err == nil {
		if n, err := strconv.Atoi(v); err == nil && slices.Contains(KeepChoices, n) {
			return n
		}
	}
	return DefaultKeepDays
}

func (s *Service) location(ctx context.Context) *time.Location { return usertz.Location(ctx, s.Store) }

func (s *Service) ForBot(ctx context.Context, botID string) ([]domain.MailAccount, error) {
	all, err := s.Store.MailAccounts(ctx)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(all, func(a domain.MailAccount) bool { return !slices.Contains(a.BotIDs, botID) }), nil
}

func copied(a domain.MailAccount) bool { return len(a.BotIDs) > 0 }

var errSignIn = errors.New("the sign-in is no longer accepted; the user has to enter the password again in Settings › Connections")

var errNoSecret = fmt.Errorf("%w: the stored sign-in cannot be read", mailbox.ErrSignIn)

func at(a domain.MailAccount, srv domain.MailServer) mailbox.Account {
	return mailbox.Account{Address: a.Address, User: a.User, Host: srv.Host, Port: srv.Port, Security: srv.Security}
}

func (s *Service) credentials(ctx context.Context, a domain.MailAccount) (in, out mailbox.Account, err error) {
	in, out = at(a, a.IMAP), at(a, a.SMTP)
	if a.Auth == domain.MailAuthMicrosoft {
		tok, err := s.ms.token(ctx, a.ID)
		in.Token, out.Token = tok, tok
		return in, out, err
	}
	sec, err := s.Store.MailSecret(ctx, a.ID)
	if err != nil {
		return in, out, errNoSecret
	}
	in.Password, out.Password = string(sec), string(sec)
	return in, out, nil
}

func (s *Service) with(ctx context.Context, id string, f func(c *mailbox.Conn) error) error {
	w := s.worker(id)
	if w == nil {
		if _, err := s.Store.MailAccount(ctx, id); err != nil {
			return errGone
		}
		if w = s.startWorker(id); w == nil {
			return errors.New("the server is stopping")
		}
	}
	return w.do(ctx, f)
}

var errGone = errors.New("the account was removed from Acorn")

func (s *Service) markTold(ctx context.Context, id string) (first bool) {
	return s.setTold(ctx, id, true)
}

func (s *Service) clearTold(ctx context.Context, id string) { s.setTold(ctx, id, false) }

func (s *Service) setTold(ctx context.Context, id string, told bool) (changed bool) {
	s.flagMu.Lock()
	defer s.flagMu.Unlock()
	m := map[string]bool{}
	if v, err := s.Store.Setting(ctx, settingTold); err == nil {
		_ = json.Unmarshal([]byte(v), &m)
	}
	if m[id] == told {
		return false
	}
	if told {
		m[id] = true
	} else {
		delete(m, id)
	}
	if err := s.Store.SetSetting(ctx, settingTold, js(m)); err != nil {
		s.Log.Error("mail: note that the user was told", "err", err)
	}
	return true
}
