// Package sites keeps a bot to the websites the user chose (Settings ›
// Access, "Use the internet").
//
// The bot's commands and its agent run in a sandbox without a network
// (sandbox.Net). The one way out is a proxy of the server, a door of the
// bot's own. It opens a connection by the name of the website, never by a
// number, and only when the name is on the list of the bot or needed by its
// brain. What the server itself opens for the bot (web_fetch, watched pages)
// passes the same check through Client.
package sites

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"syscall"
	"time"

	"acorn/internal/deps"
	"acorn/internal/domain"
	"acorn/internal/linkpreview"
	"acorn/internal/runtime"
	"acorn/internal/sandbox"
	"acorn/internal/store"
)

// Config is what the Service needs.
type Config struct {
	Store   *store.Store
	DataDir string
	Sandbox *sandbox.Sandbox
	// Acorn is the address of this server as bots reach it ("127.0.0.1:7777").
	Acorn string
	// Brain names the hosts that the agent of a bot talks to. ok is false for
	// an agent Acorn does not know.
	Brain func(ctx context.Context, bot domain.Bot) (hosts []string, ok bool)
	// Blocked hears of each website that a bot was kept from.
	Blocked func(botID, host string)
	Log     *slog.Logger
}

// Service decides and holds the doors.
type Service struct {
	cfg  Config
	dial func(ctx context.Context, network, addr string) (net.Conn, error)

	mu     sync.Mutex
	doors  map[string]*door
	closed bool
}

// New makes the service.
func New(cfg Config) *Service {
	deps.Check("sites", cfg, "Log")
	if cfg.Log == nil {
		cfg.Log = slog.Default()
	}
	s := &Service{cfg: cfg, doors: map[string]*door{}}
	s.dialWith(linkpreview.DialPublic)
	return s
}

// dialWith sets the check that each address passes before it is dialled.
func (s *Service) dialWith(control func(context.Context, string, string, syscall.RawConn) error) {
	s.dial = (&net.Dialer{Timeout: 15 * time.Second, ControlContext: control}).DialContext
}

// BlockedError says why a website stays closed.
type BlockedError struct {
	Host string
	// Off: the bot has no internet at all, so nobody is asked.
	Off bool
}

func (e *BlockedError) Error() string {
	switch {
	case e.Off:
		return fmt.Sprintf("Acorn did not open %s: the user turned the internet off for this bot.", e.Host)
	case !named(e.Host):
		return fmt.Sprintf("Acorn did not open %s: this bot opens websites of a list, by name and not by number.", e.Host)
	}
	return fmt.Sprintf("Acorn did not open %s: it is not on the list of websites of this bot. The user gets a card to allow it; you hear about the answer.", e.Host)
}

func named(host string) bool { _, ok := domain.CleanHost(host); return ok }

// Check returns nil when the bot may open host, else a *BlockedError. The
// permissions are read each time, so a change counts at once.
func (s *Service) Check(ctx context.Context, botID, host string) error {
	bot, err := s.cfg.Store.Bot(ctx, botID)
	if err != nil {
		return err
	}
	if !bot.Permissions.Limited() || bot.Permissions.AllowsHost(host) || domain.SiteMatch(s.BrainHosts(ctx, bot), host) {
		return nil
	}
	return &BlockedError{Host: domain.Truncate(host, 253), Off: bot.Permissions.Internet == domain.InternetOff}
}

// BrainHosts are open to a bot whatever its list says, because its agent does
// not work without them.
func (s *Service) BrainHosts(ctx context.Context, bot domain.Bot) []string {
	hosts, _ := s.cfg.Brain(ctx, bot)
	return hosts
}

// Note tells a bot what it may open. The list is not in it: it changes while
// the bot works.
func (s *Service) Note(bot domain.Bot) string {
	p := bot.Permissions
	if !p.Limited() {
		return ""
	}
	commands := "This holds for your commands too: they go through a proxy (HTTP_PROXY and HTTPS_PROXY are set), and there is no other way out, no DNS and no plain IP addresses."
	if !s.cfg.Sandbox.CanLimitNet() {
		commands = "Keep to it in your commands as well, although this server cannot enforce it there."
	}
	if p.Internet == domain.InternetOff {
		return "The user turned the internet off for you. " + commands + " Work with what you have, and say so when a task needs the internet."
	}
	return "You may open only the websites on a list of the user. " + commands + ` A website that is not on it answers "403" (from curl and git: "CONNECT tunnel failed, response 403"). Then the user gets a card to allow it, and their yes comes to you as a message: go on with other work, or say which website you need and why, and end your turn. Never look for a way around it.`
}

// refuse is Check that also tells the user.
func (s *Service) refuse(ctx context.Context, botID, host string) error {
	err := s.Check(ctx, botID, host)
	var b *BlockedError
	if errors.As(err, &b) && named(host) {
		clean, _ := domain.CleanHost(host)
		s.cfg.Log.Info("sites: a website was not opened", "bot", botID, "host", clean)
		s.cfg.Blocked(botID, clean)
	}
	return err
}

// Client opens web pages for a bot inside the server. base is what a bot
// without a list uses.
func (s *Service) Client(botID string, base *http.Client) *http.Client {
	out := *base
	plain := base.Transport
	if plain == nil {
		plain = http.DefaultTransport
	}
	out.Transport = &checked{s: s, botID: botID, plain: plain, guarded: transport(s.dial)}
	return &out
}

// transport is for hosts on a list. No proxy: one from the environment would
// look the name up itself, past the check of the address.
func transport(dial func(ctx context.Context, network, addr string) (net.Conn, error)) *http.Transport {
	return &http.Transport{Proxy: nil, DialContext: dial, TLSHandshakeTimeout: 15 * time.Second,
		MaxIdleConnsPerHost: 2, IdleConnTimeout: 30 * time.Second, ForceAttemptHTTP2: true}
}

// checked looks at every request, so also at each redirect.
type checked struct {
	s       *Service
	botID   string
	plain   http.RoundTripper
	guarded *http.Transport
}

func (c *checked) RoundTrip(r *http.Request) (*http.Response, error) {
	bot, err := c.s.cfg.Store.Bot(r.Context(), c.botID)
	if err != nil {
		return nil, err
	}
	if !bot.Permissions.Limited() {
		return c.plain.RoundTrip(r)
	}
	if err := c.s.refuse(r.Context(), c.botID, r.URL.Hostname()); err != nil {
		return nil, err
	}
	return c.guarded.RoundTrip(r)
}

// Wrap returns what starts a command of a bot: in the sandbox, and without a
// network of its own when the bot is limited. dir is the folder of the bot.
func (s *Service) Wrap(dir string) runtime.WrapFunc {
	sb := s.cfg.Sandbox
	open := sb.For(dir)
	return func(path string, args []string) (string, []string) {
		if !sb.CanLimitNet() || filepath.Base(filepath.Dir(dir)) != "bots" {
			return open.Apply(path, args)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		bot, err := s.cfg.Store.Bot(ctx, filepath.Base(dir))
		if err == nil && !bot.Permissions.Limited() {
			return open.Apply(path, args)
		}
		var n sandbox.Net
		if err == nil {
			n, err = s.net(ctx, bot.ID)
		}
		if err != nil {
			// Rather no command than one without the limit.
			s.cfg.Log.Error("sites: a command of a bot did not start", "folder", dir, "err", err)
			return "/bin/sh", []string{"-c", `echo "Acorn could not limit the internet of this bot, so the command did not start." >&2; exit 126`}
		}
		return sb.ForNet(dir, n)(path, args)
	}
}

// net opens the door of a bot when it is not open yet.
func (s *Service) net(ctx context.Context, botID string) (sandbox.Net, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return sandbox.Net{}, errors.New("the server stops")
	}
	d := s.doors[botID]
	if d == nil {
		s.forgetDeleted(ctx)
		l, err := s.listen(botID)
		if err != nil {
			return sandbox.Net{}, err
		}
		d = newDoor(s, botID, l)
		s.doors[botID] = d
	}
	n := sandbox.Net{Acorn: s.cfg.Acorn}
	switch a := d.l.Addr().(type) {
	case *net.UnixAddr:
		n.Socket = a.Name
	case *net.TCPAddr:
		n.Proxy = a.String()
	}
	return n, nil
}

// forgetDeleted closes the doors of bots that are gone. It needs s.mu.
func (s *Service) forgetDeleted(ctx context.Context) {
	for id, d := range s.doors {
		if _, err := s.cfg.Store.Bot(ctx, id); errors.Is(err, store.ErrNotFound) {
			d.close()
			delete(s.doors, id)
		}
	}
}

// listen: a socket in the data folder, which only the bot's own sandbox shows.
// Seatbelt cannot put a program between the bot and the socket, so on macOS
// it is a port of this machine, and the bot's profile opens only that one.
func (s *Service) listen(botID string) (net.Listener, error) {
	if s.cfg.Sandbox.Kind() == sandbox.ModeSeatbelt {
		return net.Listen("tcp", "127.0.0.1:0")
	}
	dir := filepath.Join(s.cfg.DataDir, "run", "net")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	sum := sha256.Sum256([]byte(botID))
	p := filepath.Join(dir, hex.EncodeToString(sum[:6]))
	_ = os.Remove(p) // left by a server that did not stop cleanly
	return net.Listen("unix", p)
}

// Recheck ends the connections a bot may no longer have.
func (s *Service) Recheck(ctx context.Context, botID string) {
	s.mu.Lock()
	d := s.doors[botID]
	s.mu.Unlock()
	if d != nil {
		// A client that hangs up right after its change must not make each
		// check fail.
		d.recheck(context.WithoutCancel(ctx))
	}
}

// Close shuts all doors.
func (s *Service) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	for _, d := range s.doors {
		d.close()
	}
}

// State is what the app shows beside the switch.
type State struct {
	// Commands: the list also holds for the bot's commands. Else Why says
	// what is missing.
	Commands bool   `json:"commands"`
	Why      string `json:"why,omitempty"`
	// Brain are the hosts that stay open for the bot's agent.
	Brain []string `json:"brain"`
	// BrainKnown is false for an agent whose addresses Acorn does not know:
	// they must be on the list.
	BrainKnown bool `json:"brainKnown"`
}

// State describes a bot.
func (s *Service) State(ctx context.Context, bot domain.Bot) State {
	hosts, known := s.cfg.Brain(ctx, bot)
	slices.Sort(hosts)
	return State{Commands: s.cfg.Sandbox.CanLimitNet(), Why: s.cfg.Sandbox.NetReason(),
		Brain: domain.NonNil(slices.Compact(hosts)), BrainKnown: known}
}
