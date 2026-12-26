// Package calendars reads and changes the user's calendars on CalDAV servers
// (iCloud, Fastmail, Nextcloud, others), so that the calendar tools of the
// bots also work while no Mac is awake. The tools are those of package apple:
// for them an account is one more device that answers the same requests.
package calendars

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"acorn/internal/apple"
	"acorn/internal/deps"
	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/httpx"
	"acorn/internal/ownserver"
	"acorn/internal/store"
	"acorn/internal/usertz"
)

// TypeUpdated is the event that carries a new Overview.
const TypeUpdated = "calendars.updated"

const prefix = "calendar_account:"

// account is what is kept, sealed: the password is part of it.
type account struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Provider  string    `json:"provider"`
	Server    string    `json:"server"`
	User      string    `json:"user"`
	Password  string    `json:"password"`
	BotIDs    []string  `json:"botIds"`
	Default   string    `json:"default,omitempty"` // the calendar for new events
	CreatedAt time.Time `json:"createdAt"`

	// As the server said it last.
	Calendars []Calendar `json:"calendars"`
	Addresses []string   `json:"addresses,omitempty"`

	// broken: what is kept cannot be opened, as after a restore with another
	// key. Only the ID is known then.
	broken bool
}

// login is what the server is asked with.
type login struct{ server, user, password string }

func (a account) login() login { return login{a.Server, a.User, a.Password} }

// State is how an account is.
type State string

const (
	StateOK          State = "ok"
	StateSignIn      State = "sign_in"
	StateUnreachable State = "unreachable"
)

// Status is how the last contact with the server went.
type Status struct {
	State     State      `json:"state"`
	Message   string     `json:"message,omitempty"`
	CheckedAt *time.Time `json:"checkedAt,omitempty"`
}

// Account is an account as the app shows it.
type Account struct {
	ID        string     `json:"id"`
	Name      string     `json:"name"`
	Provider  string     `json:"provider"`
	Server    string     `json:"server"`
	User      string     `json:"user"`
	BotIDs    []string   `json:"botIds"`
	Default   string     `json:"defaultCalendar"`
	Calendars []Calendar `json:"calendars"`
	CreatedAt time.Time  `json:"createdAt"`
	Status    Status     `json:"status"`
}

// Provider is a service whose address Acorn knows.
type Provider struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Server is empty when the user has to enter it.
	Server      string   `json:"server"`
	UserLabel   string   `json:"userLabel"`
	PasswordURL string   `json:"passwordUrl,omitempty"`
	Steps       []string `json:"steps"`

	davRoot   string // CalDAV is in "dav" below it, when the user enters only the host
	nameOfOwn bool   // the name says something, so an account can have it
}

// Providers, in the order of the form. Google is not one of them: its CalDAV
// takes no passwords.
var Providers = []Provider{
	{ID: "icloud", Name: "iCloud", nameOfOwn: true, Server: "https://caldav.icloud.com", UserLabel: "Apple Account", PasswordURL: "https://account.apple.com/account/manage",
		Steps: []string{"Open your Apple Account page and sign in.", "Choose App-Specific Passwords, then add one with the name “Acorn”.", "Copy the password and paste it here."}},
	{ID: "fastmail", Name: "Fastmail", nameOfOwn: true, Server: "https://caldav.fastmail.com", UserLabel: "Email address", PasswordURL: "https://app.fastmail.com/settings/security/apppasswords",
		Steps: []string{"Open the page for app passwords.", "Make one with access to calendars.", "Copy the password and paste it here."}},
	{ID: "nextcloud", Name: "Nextcloud", nameOfOwn: true, davRoot: "/remote.php", UserLabel: "User name",
		Steps: []string{"In Nextcloud, open Settings › Security.", "Under Devices & sessions, make an app password with the name “Acorn”.", "Copy the password and paste it here."}},
	{ID: other, Name: "Other", UserLabel: "User name", Steps: []string{}},
}

const other = "other" // the provider of a server that Acorn does not know

func providerOf(id string) (Provider, bool) {
	i := slices.IndexFunc(Providers, func(p Provider) bool { return p.ID == id })
	if i < 0 {
		return Provider{}, false
	}
	return Providers[i], true
}

// Overview is GET /api/calendars.
type Overview struct {
	Accounts  []Account  `json:"accounts"`
	Providers []Provider `json:"providers"`
}

// Deps are what the service works with. Log and Now have defaults.
type Deps struct {
	Store *store.Store
	Bus   events.Publisher
	Log   *slog.Logger
	Now   func() time.Time
}

// Service keeps the accounts.
type Service struct {
	Deps
	http   *http.Client
	mu     sync.Mutex // one change of an account at a time
	stMu   sync.Mutex
	states map[string]Status
	seen   map[string]time.Time // when the calendars of an account were read
}

// New makes the service.
func New(d Deps) *Service {
	deps.Check("calendars", d, "Log", "Now")
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Log == nil {
		d.Log = slog.Default()
	}
	return &Service{Deps: d, http: ownserver.Client(requestTime), states: map[string]Status{}, seen: map[string]time.Time{}}
}

// Run looks once at every account, so that the app shows what is wrong.
func (s *Service) Run(ctx context.Context) {
	l, err := s.accounts(ctx)
	if err != nil {
		s.Log.Error("calendars: read the accounts", "err", err)
		return
	}
	for _, a := range l {
		if a.broken {
			s.Log.Warn("calendars: an account cannot be opened any more", "account", a.ID)
			continue
		}
		if _, err := s.refresh(ctx, a); err != nil && ctx.Err() == nil {
			s.Log.Info("calendars: an account was not read", "account", a.ID, "err", err)
		}
	}
}

func (s *Service) accounts(ctx context.Context) ([]account, error) {
	raw, err := s.Store.SettingsWithPrefix(ctx, prefix)
	if err != nil {
		return nil, err
	}
	var out []account
	for k := range raw {
		a, err := s.account(ctx, strings.TrimPrefix(k, prefix))
		if errors.Is(err, store.ErrNotFound) { // deleted a moment ago
			continue
		}
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	slices.SortFunc(out, func(a, b account) int { return cmp.Or(a.CreatedAt.Compare(b.CreatedAt), strings.Compare(a.ID, b.ID)) })
	return out, nil
}

func (s *Service) account(ctx context.Context, id string) (account, error) {
	raw, err := s.Store.OpenSetting(ctx, prefix+id)
	switch {
	case errors.Is(err, store.ErrCannotOpen):
		return account{ID: id, Name: "Calendar account", Provider: other, broken: true}, nil
	case err != nil:
		return account{}, err
	case raw == "":
		return account{}, store.ErrNotFound
	}
	var a account
	return a, json.Unmarshal([]byte(raw), &a)
}

func (s *Service) save(ctx context.Context, a account) error {
	return s.Store.SealSetting(ctx, prefix+a.ID, string(domain.MustJSON(a)))
}

func (s *Service) publish(ctx context.Context) {
	ov, err := s.Overview(ctx)
	if err != nil {
		s.Log.Error("calendars: tell the apps about a change", "err", err)
		return
	}
	s.Bus.Publish(TypeUpdated, ov)
}

func (s *Service) view(a account) Account {
	s.stMu.Lock()
	st, ok := s.states[a.ID]
	s.stMu.Unlock()
	if !ok {
		st = Status{State: StateOK}
	}
	if a.broken {
		st = Status{State: StateSignIn, Message: plain(errUnreadable)}
	}
	v := Account{ID: a.ID, Name: a.Name, Provider: a.Provider, Server: a.Server, User: a.User, BotIDs: domain.NonNil(a.BotIDs), Calendars: domain.NonNil(a.Calendars), CreatedAt: a.CreatedAt, Status: st}
	if c, ok := a.standard(); ok {
		v.Default = c.URL
	}
	return v
}

// Overview lists the accounts.
func (s *Service) Overview(ctx context.Context) (Overview, error) {
	ov := Overview{Accounts: []Account{}, Providers: Providers}
	l, err := s.accounts(ctx)
	for _, a := range l {
		ov.Accounts = append(ov.Accounts, s.view(a))
	}
	return ov, err
}

// standard is the calendar for new events.
func (a account) standard() (Calendar, bool) {
	var first *Calendar
	for i, c := range a.Calendars {
		if c.ReadOnly {
			continue
		}
		if c.URL == a.Default {
			return c, true
		}
		if first == nil || first.Shared && !c.Shared {
			first = &a.Calendars[i]
		}
	}
	if first == nil {
		return Calendar{}, false
	}
	return *first, true
}

func (s *Service) client(a account) (*dav, error) {
	if a.broken {
		return nil, errUnreadable
	}
	u, err := ownserver.Clean(a.Server)
	if err != nil {
		return nil, err
	}
	return &dav{http: s.http, base: u, user: a.User, pass: a.Password}, nil
}

var errUnreadable = errors.New("Acorn cannot read this account any more. Enter the sign-in again, or delete the account")

// stateOf is what an error says about the server. One that is about the
// request, like an event that is not there, says that the server works.
func stateOf(err error) State {
	_, away := errors.AsType[unreachable](err)
	_, down := errors.AsType[fault](err)
	switch {
	case errors.Is(err, errSignIn):
		return StateSignIn
	case away, down, errors.Is(err, errNoDAV):
		return StateUnreachable
	}
	return StateOK
}

// note keeps how a contact went and tells the apps when that is new. The time
// for the request may be over; the result counts all the same.
func (s *Service) note(ctx context.Context, a account, err error) {
	if errors.Is(err, context.Canceled) {
		return
	}
	ctx = context.WithoutCancel(ctx)
	if err != nil { // a sign-in that was replaced meanwhile says nothing about the new one
		if is, gone := s.account(ctx, a.ID); gone != nil || is.login() != a.login() {
			return
		}
	}
	now := s.Now()
	st := Status{State: stateOf(err), CheckedAt: &now}
	switch st.State {
	case StateSignIn:
		st.Message = "The server does not accept the password any more."
	case StateUnreachable:
		st.Message = plain(err)
	}
	s.stMu.Lock()
	old := s.states[a.ID]
	s.states[a.ID] = st
	s.stMu.Unlock()
	if old.State != st.State || old.Message != st.Message {
		s.publish(ctx)
	}
}

// plain says an error of a server in words for the user.
func plain(err error) string {
	if u, ok := errors.AsType[unreachable](err); ok {
		return u.Error()
	}
	switch {
	case errors.Is(err, errSignIn):
		return "The server does not accept this user name and password."
	case errors.Is(err, errNoDAV):
		return "There is no calendar server at this address."
	}
	msg := err.Error()
	return strings.ToUpper(msg[:1]) + msg[1:] + "."
}

// look asks the server for the calendars of an account.
func (s *Service) look(ctx context.Context, a account) (found, error) {
	c, err := s.client(a)
	if err != nil {
		return found{}, err
	}
	f, err := c.discover(ctx)
	s.note(ctx, a, err)
	return f, err
}

// refresh reads the calendars of an account again.
func (s *Service) refresh(ctx context.Context, a account) (account, error) {
	f, err := s.look(ctx, a)
	if err != nil {
		return a, err
	}
	return s.keep(ctx, a, f)
}

// keep saves the calendars that were found with the sign-in of a.
func (s *Service) keep(ctx context.Context, a account, f found) (account, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now, err := s.account(ctx, a.ID) // it may have changed or gone meanwhile
	if err != nil {
		return a, err
	}
	if now.login() != a.login() { // these are the calendars of the old sign-in
		return now, nil
	}
	s.stMu.Lock()
	s.seen[a.ID] = s.Now()
	s.stMu.Unlock()
	if slices.Equal(now.Calendars, f.calendars) && slices.Equal(now.Addresses, f.addresses) {
		return now, nil
	}
	now.Calendars, now.Addresses = f.calendars, f.addresses
	if err := s.save(ctx, now); err != nil {
		return a, err
	}
	s.publish(ctx)
	return now, nil
}

// fresh is an account whose list of calendars is not older than ten minutes.
func (s *Service) fresh(ctx context.Context, id string) (account, error) {
	a, err := s.account(ctx, id)
	if err != nil {
		return a, err
	}
	s.stMu.Lock()
	at := s.seen[id]
	s.stMu.Unlock()
	if s.Now().Sub(at) < 10*time.Minute {
		return a, nil
	}
	return s.refresh(ctx, a)
}

// Input adds an account or changes one; fields that are nil stay.
type Input struct {
	Provider *string   `json:"provider"`
	Server   *string   `json:"server"`
	User     *string   `json:"user"`
	Password *string   `json:"password"`
	Name     *string   `json:"name"`
	BotIDs   *[]string `json:"botIds"`
	Default  *string   `json:"defaultCalendar"`
}

// Set adds an account (id "") or changes one. The server is asked before
// anything is kept. An *httpx.Error is something the user can put right.
func (s *Service) Set(ctx context.Context, id string, in Input) (Account, error) {
	if err := s.keepKnownBots(ctx, &in); err != nil {
		return Account{}, err
	}
	was, err := s.toChange(ctx, id, in)
	if err != nil {
		return Account{}, err
	}
	asked, err := in.apply(was)
	if err != nil {
		return Account{}, err
	}
	var f found
	if asked.login() != was.login() {
		if f, err = s.signIn(ctx, asked); err != nil {
			return Account{}, err
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	// The server took its time, and another change may have been saved
	// meanwhile. So only what this change is about goes over it.
	if id != "" {
		if was, err = s.account(ctx, id); err != nil {
			return Account{}, err
		}
	}
	a, err := in.apply(was)
	if err != nil {
		return Account{}, err
	}
	signedIn := a.login() != was.login()
	if signedIn {
		if a.login() != asked.login() || f.calendars == nil {
			return Account{}, httpx.Err(409, "conflict", "The sign-in of this account was changed somewhere else at the same time.", "Try again.")
		}
		a.Calendars, a.Addresses = f.calendars, f.addresses
	}
	if err := in.checkDefault(a); err != nil {
		return Account{}, err
	}
	if err := s.tellApart(ctx, &a, in); err != nil {
		return Account{}, err
	}
	if err := s.save(ctx, a); err != nil {
		return Account{}, err
	}
	if signedIn {
		now := s.Now()
		s.stMu.Lock()
		s.states[a.ID], s.seen[a.ID] = Status{State: StateOK, CheckedAt: &now}, now
		s.stMu.Unlock()
	}
	s.publish(ctx)
	return s.view(a), nil
}

// keepKnownBots takes bots out of an Input that were deleted meanwhile.
func (s *Service) keepKnownBots(ctx context.Context, in *Input) error {
	if in.BotIDs == nil {
		return nil
	}
	known := []string{}
	for _, b := range *in.BotIDs {
		_, err := s.Store.Bot(ctx, b)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
		if err == nil && !slices.Contains(known, b) {
			known = append(known, b)
		}
	}
	in.BotIDs = &known
	return nil
}

// toChange is the account that an Input is for; id "" is a new one.
func (s *Service) toChange(ctx context.Context, id string, in Input) (account, error) {
	if id != "" {
		return s.account(ctx, id)
	}
	p, ok := providerOf(cmp.Or(domain.Deref(in.Provider), other))
	if !ok {
		return account{}, httpx.Invalid("This service is not known.", "")
	}
	return account{ID: domain.NewID(), CreatedAt: s.Now().UTC(), Provider: p.ID, Server: p.Server, BotIDs: []string{}}, nil
}

// apply puts the fields that are given into an account.
func (in Input) apply(was account) (account, error) {
	a := was
	a.broken = false
	provider, _ := providerOf(a.Provider)
	if address := strings.TrimSpace(domain.Deref(in.Server)); address != "" {
		u, err := ownserver.Clean(address)
		if err != nil {
			return a, httpx.Err(400, "server", err.Error(), "")
		}
		if provider.davRoot != "" && !strings.Contains(u.Path, provider.davRoot) {
			u = u.JoinPath(provider.davRoot, "dav")
		}
		a.Server = strings.TrimSuffix(u.String(), "/")
	}
	if a.Server == "" {
		return a, httpx.Err(400, "server", "Enter the address of the server.", "")
	}
	if in.User != nil {
		a.User = strings.TrimSpace(*in.User)
	}
	if a.User == "" || strings.ContainsAny(a.User, "\r\n") || a.User != was.User && strings.Contains(a.User, ":") {
		return a, httpx.Err(400, "user", "Enter the user name.", "")
	}
	password := strings.TrimSpace(domain.Deref(in.Password))
	// The old password belongs to the old server.
	if password == "" && (was.Password == "" || a.Server != was.Server || a.User != was.User) {
		return a, httpx.Err(400, "password", "Enter the password.", "")
	}
	a.Password = cmp.Or(password, was.Password)
	if in.BotIDs != nil {
		a.BotIDs = *in.BotIDs
	}
	if in.Name != nil {
		a.Name = domain.Truncate(strings.Join(strings.Fields(*in.Name), " "), 60)
	}
	if a.Name == "" || was.broken && in.Name == nil {
		a.Name = defaultName(a)
	}
	if in.Default != nil {
		a.Default = *in.Default
	}
	return a, nil
}

func (in Input) checkDefault(a account) error {
	if id := domain.Deref(in.Default); id != "" && !slices.ContainsFunc(a.Calendars, func(c Calendar) bool { return c.URL == id && !c.ReadOnly }) {
		return httpx.Invalid("This calendar cannot take new events.", "")
	}
	return nil
}

// signIn asks the server for the calendars before an account is kept.
func (s *Service) signIn(ctx context.Context, a account) (found, error) {
	c, err := s.client(a)
	if err != nil {
		return found{}, err
	}
	f, err := c.discover(ctx)
	switch {
	case errors.Is(err, errSignIn):
		hint := ""
		if p, _ := providerOf(a.Provider); len(p.Steps) > 0 {
			hint = p.Name + " needs an app password, not your normal one."
		}
		return found{}, httpx.Err(400, "password", plain(err), hint)
	case err != nil:
		return found{}, httpx.Err(400, "server", plain(err), "")
	case len(f.calendars) == 0:
		return found{}, httpx.Err(400, "server", "This account has no calendars.", "")
	}
	return f, nil
}

// tellApart refuses an account that is there already and a name that another
// one has: bots tell the accounts apart by it. A name that the user did not
// choose gets the user name behind it.
func (s *Service) tellApart(ctx context.Context, a *account, in Input) error {
	all, err := s.accounts(ctx)
	if err != nil {
		return err
	}
	for _, x := range all {
		switch {
		case x.ID == a.ID || x.broken:
		case x.Server == a.Server && strings.EqualFold(x.User, a.User):
			return httpx.Err(400, "exists", "This account is there already.", "")
		case !strings.EqualFold(x.Name, a.Name):
		case domain.Deref(in.Name) != "":
			return httpx.Err(400, "name", "Another account has this name.", "")
		default:
			a.Name += " (" + a.User + ")"
		}
	}
	return nil
}

func defaultName(a account) string {
	if p, _ := providerOf(a.Provider); p.nameOfOwn {
		return p.Name
	}
	if u, err := ownserver.Clean(a.Server); err == nil {
		return u.Hostname()
	}
	return "Calendar"
}

// Delete forgets an account. The calendars stay on the server.
func (s *Service) Delete(ctx context.Context, id string) error {
	s.mu.Lock()
	there, err := s.Store.TakeSetting(ctx, prefix+id)
	s.mu.Unlock()
	if err != nil {
		return err
	}
	if !there {
		return store.ErrNotFound
	}
	s.stMu.Lock()
	delete(s.states, id)
	delete(s.seen, id)
	s.stMu.Unlock()
	s.publish(ctx)
	return nil
}

// Check reads the calendars of an account now. What is wrong with the server
// is in its status.
func (s *Service) Check(ctx context.Context, id string) (Account, error) {
	a, err := s.account(ctx, id)
	if err != nil {
		return Account{}, err
	}
	if f, err := s.look(ctx, a); err == nil {
		if a, err = s.keep(ctx, a, f); err != nil {
			return Account{}, err
		}
	}
	return s.view(a), nil
}

// ForBot lists the accounts that the user gave a bot. "" is Acorn itself: it
// may read all of them, and also gets one that cannot be opened, so that it
// can say so.
func (s *Service) ForBot(ctx context.Context, botID string) ([]apple.Account, error) {
	l, err := s.accounts(ctx)
	var out []apple.Account
	for _, a := range l {
		if botID == "" || slices.Contains(a.BotIDs, botID) {
			out = append(out, apple.Account{ID: a.ID, Name: a.Name})
		}
	}
	return out, err
}

func (s *Service) loc(ctx context.Context) *time.Location { return usertz.Location(ctx, s.Store) }
