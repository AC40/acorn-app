// Package mailaccounts keeps the user's mailboxes: one sign-in per address,
// one connection per account, a local copy of the mail of the last months for
// the bots the user chose, and sending that always asks.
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

// Events the service publishes.
const EventUpdated = "mail.updated"

// Settings.
const (
	settingKeepDays  = "mail_keep_days"
	settingMicrosoft = "mail_microsoft_client_id"
	settingTenant    = "mail_microsoft_tenant"
	settingTold      = "mail_told"
)

// DefaultKeepDays is how far back the copy goes.
const DefaultKeepDays = 90

// KeepChoices are the choices for it.
var KeepChoices = []int{30, 90, 180, 365}

// Notifier tells the user something that is not about one bot.
type Notifier interface {
	Notify(ctx context.Context, botID, title, body string, itemID *string) (domain.Notification, error)
}

// Engine is what the service needs of the engine.
type Engine interface {
	// Readers says which bots read along in the conversation of a call: the
	// members of the group, the owner and the group of a task, a bot that asked.
	Readers(ctx context.Context, call tools.Call) ([]string, error)
	// TurnOf names the turn of a tool call.
	TurnOf(ctx context.Context, call tools.Call) string
}

// Deps are what the service works with. Log has a default.
type Deps struct {
	Store     *store.Store
	Bus       events.Publisher
	Notify    Notifier
	Approvals approvals.Checker
	Engine    Engine
	Files     *files.Manager
	DataDir   string
	Log       *slog.Logger
	// Hidden gives a function that takes out of a text of a time what the
	// user told a bot to forget.
	Hidden func(ctx context.Context, botID string) (func(at time.Time, text string) string, error)
	// Arrived is called when new mail came into the inbox of an account, or
	// when an account works again.
	Arrived func(accountID string)
}

// Service manages the accounts.
type Service struct {
	Deps
	Now    func() time.Time
	Finder *mailbox.Finder
	HTTP   *http.Client // for the sign-in at Microsoft

	copy    *mailCopy
	ms      *microsoft
	mu      sync.Mutex
	base    context.Context
	stop    context.CancelFunc
	workers map[string]*worker
	wg      sync.WaitGroup
	flagMu  sync.Mutex
	outMu   sync.Mutex // one new line in the outbox at a time
	timing  timing
}

// timing is changed by tests.
type timing struct {
	retry   []time.Duration // waits after a failed connection
	signIn  []time.Duration // waits after a refused sign-in, then slow
	slow    time.Duration
	folders time.Duration // between two looks at all folders
	flags   time.Duration
	batch   int
	sent    []time.Duration // looks into the sent folder after a broken line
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

// New opens the local copy in the data folder.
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

// Close ends the connections.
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

// Start connects all accounts. They stay connected until ctx ends.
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
		if s.workers[id] == w { // it ended by itself; the next call starts a new one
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

// restart takes up new settings of an account.
func (s *Service) restart(id string) {
	s.stopWorker(id)
	s.startWorker(id)
}

func (s *Service) worker(id string) *worker {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.workers[id]
}

// publish tells the apps about the present state.
func (s *Service) publish(ctx context.Context) {
	if ov, err := s.Overview(ctx); err == nil {
		s.Bus.Publish(EventUpdated, ov)
	}
}

// KeepDays is how many days the copy goes back.
func (s *Service) KeepDays(ctx context.Context) int {
	if v, err := s.Store.Setting(ctx, settingKeepDays); err == nil {
		if n, err := strconv.Atoi(v); err == nil && slices.Contains(KeepChoices, n) {
			return n
		}
	}
	return DefaultKeepDays
}

func (s *Service) location(ctx context.Context) *time.Location { return usertz.Location(ctx, s.Store) }

// ForBot lists the accounts the user gave a bot.
func (s *Service) ForBot(ctx context.Context, botID string) ([]domain.MailAccount, error) {
	all, err := s.Store.MailAccounts(ctx)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(all, func(a domain.MailAccount) bool { return !slices.Contains(a.BotIDs, botID) }), nil
}

// copied reports whether a bot may read the account; only then is a copy made.
func copied(a domain.MailAccount) bool { return len(a.BotIDs) > 0 }

// errSignIn is the state of an account whose password is not accepted.
var errSignIn = errors.New("the sign-in is no longer accepted; the user has to enter the password again in Settings › Connections")

var errNoSecret = fmt.Errorf("%w: the stored sign-in cannot be read", mailbox.ErrSignIn)

// at is an account at one of its servers, without the password.
func at(a domain.MailAccount, srv domain.MailServer) mailbox.Account {
	return mailbox.Account{Address: a.Address, User: a.User, Host: srv.Host, Port: srv.Port, Security: srv.Security}
}

// credentials make the accounts for the two servers.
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

// with runs f with the connection of an account.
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

// markTold notes that the user is told about a sign-in that does not work, so
// that one trouble gives one notification, also across restarts. It reports
// whether that is new.
func (s *Service) markTold(ctx context.Context, id string) (first bool) {
	return s.setTold(ctx, id, true)
}

// clearTold: the sign-in works, or the account is gone.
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
