// Package api serves the REST API and WebSocket of docs/PROTOCOL.md.
package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	goruntime "runtime"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"acorn/internal/approvals"
	"acorn/internal/appsources"
	"acorn/internal/auth"
	"acorn/internal/backup"
	"acorn/internal/botfile"
	"acorn/internal/botlimits"
	"acorn/internal/bots"
	"acorn/internal/chatlist"
	"acorn/internal/computer"
	"acorn/internal/deps"
	"acorn/internal/doctor"
	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/events"
	"acorn/internal/files"
	"acorn/internal/groups"
	"acorn/internal/httpx"
	"acorn/internal/linkpreview"
	"acorn/internal/mcpx"
	"acorn/internal/memory"
	"acorn/internal/notify"
	"acorn/internal/pages"
	"acorn/internal/routines"
	"acorn/internal/selfupdate"
	"acorn/internal/sites"
	"acorn/internal/skills"
	"acorn/internal/store"
	"acorn/internal/trash"
	"acorn/internal/usage"
	"acorn/internal/voice"
)

// Version is the server version (set at build time with -ldflags).
var Version = "0.4.5-dev"

// Options wires the API to the services.
type Options struct {
	Store       *store.Store
	Bus         *events.Bus
	Hub         *events.Hub
	Engine      *engine.Engine
	Bots        *bots.Service
	Groups      *groups.Service
	Approvals   *approvals.Service
	Memory      *memory.Service
	Routines    *routines.Service
	Apps        *appsources.Service
	Notify      *notify.Service
	Files       *files.Manager
	Computer    *computer.Broker
	BotTokens   *auth.BotTokens
	Skills      *skills.Library
	Usage       *usage.Service
	Limits      *usage.LimitsService
	BotLimits   *botlimits.Service
	Sites       *sites.Service
	Pages       *pages.Service
	ChatList    *chatlist.Service
	Trash       *trash.Service
	Links       *linkpreview.Service
	Backups     *backup.Service
	Doctor      *doctor.Service
	Updates     *selfupdate.Service
	BotFiles    *botfile.Service // bots as files, to give away and to take in
	Diagnostics *Diagnostics

	Agents      AgentService
	Providers   ProviderService
	Connections ConnectionService
	Voice       *voice.Service // nil: the voice endpoints answer not_configured

	// FeatureChanged is told when the user turned a feature on or off.
	FeatureChanged func(feature string, on bool)

	DataDir string
	Addr    string // where the server listens, e.g. ":7777"
	// PublicURL is how browsers reach the server (OAuth callback). Optional.
	PublicURL string
	Log       *slog.Logger
}

// Server is the HTTP API.
type Server struct {
	Options
	mux     *http.ServeMux
	started time.Time

	pairMu   sync.Mutex
	pairFail []time.Time

	glossary *voice.Glossary // names and terms; there even when voice calls are off

	favoritesMu sync.Mutex // the list of favorite models

	askedMu sync.Mutex
	asked   map[string]time.Time // when an agent was last asked for its models

	seenMu sync.Mutex
	seen   map[string]time.Time

	// streams ends when the server stops (EndStreams).
	streams    context.Context
	endStreams context.CancelFunc

	forDevices []string // the routes as registered, for the test of rights.go
}

// New builds the server and its routes.
func New(o Options) *Server {
	deps.Check("api", o, "Agents", "Providers", "Connections", "Voice", "Log")
	if o.Log == nil {
		o.Log = slog.Default()
	}
	s := &Server{Options: o, mux: http.NewServeMux(), started: time.Now(), seen: map[string]time.Time{}, asked: map[string]time.Time{}, glossary: voice.NewGlossary(o.Store)}
	s.streams, s.endStreams = context.WithCancel(context.Background())
	s.routes()
	return s
}

// Handler returns the root handler.
func (s *Server) Handler() http.Handler { return s.logged(s.recoverer(compress(s.mux))) }

// EndStreams ends the requests that have no end of their own: the live
// connections of the apps, and what bots and calls have open. The server calls
// it when it stops, after the turns have ended.
func (s *Server) EndStreams() { s.endStreams() }

// untilStop gives a request the end that EndStreams brings.
func (s *Server) untilStop(r *http.Request) (*http.Request, context.CancelFunc) {
	ctx, cancel := context.WithCancel(r.Context())
	off := context.AfterFunc(s.streams, cancel)
	return r.WithContext(ctx), func() { off(); cancel() }
}

// public routes need no token.
func (s *Server) public(pattern string, h httpx.HandlerFunc) {
	s.mux.Handle(pattern, wrap(h))
}

// device routes need a device token.
func (s *Server) device(pattern string, h httpx.HandlerFunc) { s.MountDevice(pattern, wrap(h)) }

// bot routes need a bot token.
func (s *Server) bot(pattern string, h httpx.HandlerFunc) {
	s.mux.Handle(pattern, s.botAuth(wrap(h)))
}

// MountBot serves h under pattern with bot-token auth. For /mcp/bots/{id}
// paths the token must belong to that bot. Use it for the Acorn MCP server
// (internal/mcpx) and the connection gateway.
func (s *Server) MountBot(pattern string, h http.Handler) { s.mux.Handle(pattern, s.botAuth(h)) }

// MountDevice serves h under pattern with device-token auth.
func (s *Server) MountDevice(pattern string, h http.Handler) {
	s.forDevices = append(s.forDevices, pattern)
	s.mux.Handle(pattern, s.deviceAuth(h))
}

// MountPublic serves h under pattern without auth.
func (s *Server) MountPublic(pattern string, h http.Handler) { s.mux.Handle(pattern, h) }

// wrap answers with the error of h in words for the user.
func wrap(h httpx.HandlerFunc) httpx.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) error { return inWords(h(w, r)) }
}

func (s *Server) recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				if v == http.ErrAbortHandler {
					panic(v)
				}
				s.Log.Error("api: panic", "route", route(r), "panic", v, "request", w.Header().Get("X-Request-Id"), "stack", string(debug.Stack()))
				httpx.Fail(w, r, httpx.ErrInternal)
			}
		}()
		next.ServeHTTP(w, r)
	})
}

type ctxKey int

const (
	deviceNameKey ctxKey = iota // the name of the device that calls
	rightsKey                   // what this device may do (domain.Rights)
	sessionKey                  // the bot session that calls (domain.Session)
)

func bearer(r *http.Request) string {
	if h := r.Header.Get("Authorization"); h != "" {
		if t, ok := strings.CutPrefix(h, "Bearer "); ok {
			return strings.TrimSpace(t)
		}
	}
	return ""
}

// notSignedIn is the answer to a token that was not found. A fault of the
// database is not that: the app would take it for "signed out" and stop.
func notSignedIn(err error) error {
	if errors.Is(err, store.ErrNotFound) {
		return errUnauthorized
	}
	return err
}

func (s *Server) deviceAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tok := bearer(r)
		if tok == "" && r.URL.Path == "/api/ws" {
			tok = r.URL.Query().Get("token")
		}
		if tok == "" {
			httpx.Fail(w, r, errUnauthorized)
			return
		}
		d, err := s.knownDevice(r.Context(), tok)
		if err != nil {
			httpx.Fail(w, r, notSignedIn(err))
			return
		}
		s.touch(d.ID)
		if need := needs(r); !d.Rights.Cover(need) {
			httpx.Fail(w, r, limitedErr(need))
			return
		}
		ctx := context.WithValue(auth.WithDevice(r.Context(), d.ID), deviceNameKey, d.Name)
		next.ServeHTTP(w, r.WithContext(context.WithValue(ctx, rightsKey, d.Rights)))
	})
}

// touch updates last_seen_at at most once a minute per device.
func (s *Server) touch(id string) {
	now := time.Now()
	s.seenMu.Lock()
	last := s.seen[id]
	if now.Sub(last) < time.Minute {
		s.seenMu.Unlock()
		return
	}
	s.seen[id] = now
	s.seenMu.Unlock()
	_ = s.Store.TouchDevice(context.Background(), id, now.UTC())
}

func (s *Server) botAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		session, err := s.BotTokens.Session(r.Context(), bearer(r))
		if errors.Is(err, auth.ErrBadToken) {
			httpx.Fail(w, r, httpx.Err(401, "unauthorized", "Invalid bot token.", "The bot's session is out of date; it gets a new token on its next turn."))
			return
		}
		if err != nil {
			httpx.Fail(w, r, err)
			return
		}
		if rest, ok := strings.CutPrefix(r.URL.Path, "/mcp/bots/"); ok {
			if id, _, _ := strings.Cut(rest, "/"); id != session.BotID {
				httpx.Fail(w, r, httpx.Err(403, "forbidden", "This token belongs to another bot.", ""))
				return
			}
		}
		// Which session calls stands in its token; what the call says about
		// that does not count.
		mcpx.SetSession(r.Header, session)
		// A tool or a stream of a bot can wait for hours, and nobody reads the
		// answer when the turns have ended.
		r, done := s.untilStop(r)
		defer done()
		ctx := context.WithValue(auth.WithBot(r.Context(), session.BotID), sessionKey, session)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (s *Server) routes() {
	s.public("GET /api/info", s.info)
	s.device("GET /api/ws", s.ws)
	s.deviceRoutes()
	s.botRoutes()
	s.groupRoutes()
	s.threadRoutes()
	s.fileRoutes()
	s.brainRoutes()
	s.memoryRoutes()
	s.routineRoutes()
	s.eventSourceRoutes()
	s.approvalRoutes()
	s.safetyRoutes()
	s.ruleRoutes()
	s.secretRoutes()
	s.connectionRoutes()
	s.pageRoutes()
	s.notificationRoutes()
	s.trashRoutes()
	s.internalRoutes()
	s.backupRoutes()
	s.chatListRoutes()
	s.featureRoutes()
	s.linkRoutes()
	s.doctorRoutes()
	s.updateRoutes()
	s.diagnosticsRoutes()
	s.addressRoutes()
	s.botLimitRoutes()
	s.botFileRoutes()
	s.pageDataRoutes()
	s.turnRoutes()
	s.voiceRoutes()
	s.skillRoutes()
	s.taskRoutes()
	s.usageRoutes()
	s.device("POST /api/threads/{id}/suggestion", s.suggestNext)

	s.mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		httpx.Fail(w, r, httpx.Err(404, "not_found", "There is no such API endpoint.", "Update the app or the server so both speak the same protocol."))
	})
}

// Settings keys.
const (
	SettingServerName    = "server_name"
	SettingSetupComplete = "setup_complete"
)

// abilities are what this server can do and an older one cannot (ServerInfo.Can).
var abilities = []string{"bot-files", "files.organize", "memory-imports", "routines.week", "threads.export"}

func (s *Server) serverInfo(ctx context.Context) domain.ServerInfo {
	name, _ := s.Store.Setting(ctx, SettingServerName)
	if name == "" {
		name = "Acorn"
	}
	done, _ := s.Store.Setting(ctx, SettingSetupComplete)
	host, _ := os.Hostname()
	return domain.ServerInfo{Name: name, Version: Version, SetupComplete: done == "1", Hostname: host,
		OS: goruntime.GOOS, Arch: goruntime.GOARCH, DataDir: s.DataDir, UptimeSeconds: int64(time.Since(s.started).Seconds()),
		Can: abilities, Nightlies: s.Updates != nil && s.Updates.Nightlies(ctx)}
}

// info answers anyone. Where the server runs is only for paired devices.
func (s *Server) info(w http.ResponseWriter, r *http.Request) error {
	var d domain.Device // without rights for a stranger
	if tok := bearer(r); tok != "" {
		var err error
		if d, err = s.knownDevice(r.Context(), tok); err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
	}
	in := s.serverInfo(r.Context())
	if d.ID == "" {
		in.Hostname, in.OS, in.Arch, in.UptimeSeconds = "", "", "", 0
	}
	if d.Rights != domain.RightsAll {
		in.DataDir = ""
	}
	httpx.Write(w, 200, in)
	return nil
}
