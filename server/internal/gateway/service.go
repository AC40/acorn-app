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

const clientName = "Acorn"

type Options struct {
	PublicURL      string
	Version        string
	StdioDir       string
	ConnectTimeout time.Duration
	IdleTimeout    time.Duration
	Logger         *slog.Logger
	T3Home         string
	T3Command      string
	T3Access       string
}

type Service struct {
	opts  Options
	hooks Hooks
	log   *slog.Logger

	mu        sync.Mutex
	closed    bool
	upstreams map[string]*upstream
	pending   map[string]*pendingAuth
	t3Stale   map[string]bool
	t3Signed  map[string]time.Time
	t3Wait    time.Duration

	handler  *mcpx.Handler
	statuses chan statusChange
	stop     chan struct{}
	groups   sync.WaitGroup
}

type statusChange struct {
	connID string
	status Status
}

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

func (s *Service) Handler() http.Handler { return s.handler }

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

func (s *Service) Invalidate(connID string) {
	s.mu.Lock()
	u := s.upstreams[connID]
	delete(s.upstreams, connID)
	s.mu.Unlock()
	if u != nil {
		u.close()
	}
}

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
	if old != nil {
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

func (s *Service) open(ctx context.Context, botID string, c domain.Connection) (*upstream, *session, error) {
	u := s.upstream(c)
	ses, err := u.ensure(ctx)
	if err == errClosed {
		if c, err = s.hooks.Lookup(ctx, botID, c.ID); err != nil {
			return u, nil, err
		}
		u = s.upstream(c)
		ses, err = u.ensure(ctx)
	}
	return u, ses, err
}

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
