package gateway

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"acorn/internal/deps"
	"acorn/internal/domain"
	"acorn/internal/mcpx"
)

// clientName is shown on the consent screens of sign-in servers.
const clientName = "Acorn"

// Options configure the Service.
type Options struct {
	// PublicURL is the server's base URL as the user's browser reaches it,
	// for the OAuth redirect: PublicURL + "/oauth/callback".
	PublicURL string
	Version   string
	// StdioDir is the working folder of stdio connections.
	StdioDir string
	// ConnectTimeout bounds starting a connection (npx may download
	// packages first). Default 2 minutes.
	ConnectTimeout time.Duration
	// IdleTimeout stops connections not used for this long (frees browsers
	// and processes). They start again on the next call. Default 20 minutes.
	IdleTimeout time.Duration
	Logger      *slog.Logger
	// T3Home is T3 Code's data folder, for connections to T3 Code on this
	// machine (t3local.go). Default $T3CODE_HOME or ~/.t3; "-" turns the
	// automatic T3 Code sign-in off.
	T3Home string
	// T3Command is the t3 program. Default: the one of the running T3
	// Code version, else t3 on PATH.
	T3Command string
	// T3Access is what bots may do in T3 Code (one of t3Accesses).
	// Default t3DefaultAccess.
	T3Access string
}

// Service is the MCP gateway.
type Service struct {
	opts  Options
	hooks Hooks
	log   *slog.Logger

	mu        sync.Mutex
	closed    bool
	upstreams map[string]*upstream
	pending   map[string]*pendingAuth
	// t3Stale and t3Signed track local T3 Code keys (t3local.go).
	t3Stale  map[string]bool
	t3Signed map[string]time.Time
	// t3Wait is the shortest time between two sign-ins of one connection
	// after T3 Code refused a key (no loop of new sessions).
	t3Wait time.Duration

	handler  *mcpx.Handler
	statuses chan statusChange
	stop     chan struct{}
	// groups are the clean-ups of the processes that connections started.
	groups sync.WaitGroup
}

type statusChange struct {
	connID string
	status Status
}

// New returns a gateway service. Call Close to stop all connections.
func New(opts Options, hooks Hooks) *Service {
	deps.Check("gateway", hooks)
	if opts.Version == "" {
		opts.Version = "dev"
	}
	if opts.ConnectTimeout == 0 {
		opts.ConnectTimeout = 2 * time.Minute
	}
	if opts.IdleTimeout == 0 {
		opts.IdleTimeout = 20 * time.Minute
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	s := &Service{opts: opts, hooks: hooks, log: opts.Logger, upstreams: map[string]*upstream{}, pending: map[string]*pendingAuth{},
		t3Stale: map[string]bool{}, t3Signed: map[string]time.Time{}, t3Wait: time.Minute,
		statuses: make(chan statusChange, 64), stop: make(chan struct{})}
	s.handler = mcpx.NewBackendHandler(s, hooks.Authenticate, mcpx.Options{
		ServerName: "acorn-connection",
		Version:    opts.Version,
		ServerNameFunc: func(ctx context.Context, key mcpx.Key) string {
			c, _ := hooks.Lookup(ctx, key.BotID, key.Sub)
			return c.Name
		},
		Logger: opts.Logger,
	})
	go s.janitor()
	go s.tellStatuses()
	return s
}

// Handler serves /mcp/bots/{botId}/conn/{connId}.
func (s *Service) Handler() http.Handler { return s.handler }

// Close stops every connection and waits until their programs are gone.
func (s *Service) Close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	ups := s.upstreams
	s.upstreams = map[string]*upstream{}
	s.mu.Unlock()
	close(s.stop)
	var wg sync.WaitGroup
	for _, u := range ups {
		wg.Go(u.close)
	}
	wg.Wait()
	gone := make(chan struct{})
	go func() { s.groups.Wait(); close(gone) }()
	select {
	case <-gone:
	case <-time.After(10 * time.Second):
		s.log.Warn("the programs of some connections did not end")
	}
}

// Invalidate stops a connection (after an edit or delete). The next use
// starts it with the current settings.
func (s *Service) Invalidate(connID string) {
	s.mu.Lock()
	u := s.upstreams[connID]
	delete(s.upstreams, connID)
	s.mu.Unlock()
	if u != nil {
		u.close()
	}
}

// Test (re)connects and lists tools. The returned Status says in words what
// went wrong, if anything.
func (s *Service) Test(ctx context.Context, c domain.Connection) Status {
	s.Invalidate(c.ID)
	u := s.upstream(c)
	_, err := u.ensure(ctx)
	switch {
	case ctx.Err() != nil:
		return Status{State: "error", Error: "The server did not answer in time.", Hint: "Try again."}
	case err == errClosed:
		return Status{State: "error", Error: errClosed.Message, Hint: errClosed.Hint}
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.status
}

// upstream returns the one upstream of a connection. After Close it is one
// that never starts.
func (s *Service) upstream(c domain.Connection) *upstream {
	fp := fingerprint(c)
	s.mu.Lock()
	old := s.upstreams[c.ID]
	if old != nil && old.fingerprint == fp {
		s.mu.Unlock()
		return old
	}
	u := &upstream{svc: s, conn: c, fingerprint: fp, closed: s.closed}
	if !s.closed {
		s.upstreams[c.ID] = u
	}
	s.mu.Unlock()
	if old != nil { // settings changed
		old.close()
	}
	return u
}

func (s *Service) janitor() {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-s.stop:
			return
		case <-t.C:
			s.closeIdle()
		}
	}
}

// closeIdle ends the sessions nobody used for a while.
func (s *Service) closeIdle() {
	s.mu.Lock()
	all := make([]*upstream, 0, len(s.upstreams))
	for _, u := range s.upstreams {
		all = append(all, u)
	}
	s.mu.Unlock()
	for _, u := range all {
		u.mu.Lock()
		ses := u.session
		idle := ses != nil && ses.calls == 0 && time.Since(ses.lastUsed) > s.opts.IdleTimeout
		if idle {
			ses.ending, u.session = true, nil
		}
		u.mu.Unlock()
		if idle {
			ses.client.Close()
		}
	}
}

// tell reports a status. One goroutine passes them on, so that the last one
// is also the last to arrive.
func (s *Service) tell(connID string, st Status) {
	select {
	case s.statuses <- statusChange{connID, st}:
	case <-s.stop:
	}
}

func (s *Service) tellStatuses() {
	for {
		select {
		case c := <-s.statuses:
			s.hooks.OnStatus(c.connID, c.status)
		case <-s.stop:
			return
		}
	}
}

// open returns a live session of a connection for a bot.
func (s *Service) open(ctx context.Context, botID string, c domain.Connection) (*upstream, *session, error) {
	u := s.upstream(c)
	ses, err := u.ensure(ctx)
	if err == errClosed {
		// Changed or removed while it started: once more, as it is now.
		if c, err = s.hooks.Lookup(ctx, botID, c.ID); err != nil {
			return u, nil, err
		}
		u = s.upstream(c)
		ses, err = u.ensure(ctx)
	}
	return u, ses, err
}

// ListTools implements mcpx.Backend.
func (s *Service) ListTools(ctx context.Context, key mcpx.Key) ([]*mcp.Tool, error) {
	c, err := s.hooks.Lookup(ctx, key.BotID, key.Sub)
	if err != nil {
		return nil, fmt.Errorf("this connection is not available to the bot: %w", err)
	}
	u, _, err := s.open(ctx, key.BotID, c)
	if err != nil {
		if known := s.knownTools(ctx, u, err); len(known) > 0 {
			return known, nil
		}
		return nil, err
	}
	return u.toolList(), nil
}
