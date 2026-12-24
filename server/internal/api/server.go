// Package api serves the REST API and WebSocket of docs/PROTOCOL.md.
package api

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	goruntime "runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"acorn/internal/approvals"
	"acorn/internal/appsources"
	"acorn/internal/auth"
	"acorn/internal/backup"
	"acorn/internal/bots"
	"acorn/internal/chatlist"
	"acorn/internal/computer"
	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/events"
	"acorn/internal/files"
	"acorn/internal/linkpreview"
	"acorn/internal/memory"
	"acorn/internal/notify"
	"acorn/internal/pages"
	"acorn/internal/routines"
	"acorn/internal/skills"
	"acorn/internal/store"
	"acorn/internal/trash"
	"acorn/internal/usage"
	"acorn/internal/usertz"
	"acorn/internal/voice"
)

// Version is the server version (set at build time with -ldflags).
var Version = "0.2.0-dev"

// Options wires the API to the services.
type Options struct {
	Store     *store.Store
	Bus       *events.Bus
	Hub       *events.Hub
	Engine    *engine.Engine
	Bots      *bots.Service
	Approvals *approvals.Service
	Memory    *memory.Service
	Routines  *routines.Service
	Apps      *appsources.Service
	Notify    *notify.Service
	Files     *files.Manager
	Computer  *computer.Broker
	BotTokens *auth.BotTokens
	Skills    *skills.Library      // nil: the skill endpoints answer not_configured
	Usage     *usage.Service       // nil: GET /api/usage answers not_configured
	Limits    *usage.LimitsService // nil: no plan limits (empty list)
	Pages     *pages.Service       // nil: the page endpoints answer not_configured
	ChatList  *chatlist.Service
	Trash     *trash.Service
	Links     *linkpreview.Service // nil: no link has a preview
	Backups   *backup.Service      // nil: the backup endpoints answer not_configured

	// Optional services; defaults return clear "not configured" errors.
	Agents      AgentService
	Providers   ProviderService
	Connections ConnectionService
	Voice       *voice.Service // nil: the voice endpoints answer not_configured

	// FeatureChanged is told when the user turned a feature on or off.
	FeatureChanged func(feature string, on bool)

	DataDir string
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

	cardMu sync.Mutex // answers to routine suggestions

	glossary *voice.Glossary // names and terms; there even when voice calls are off

	accessMu sync.Mutex // who may use a connection or a secret

	favoritesMu sync.Mutex // the list of favorite models

	seenMu sync.Mutex
	seen   map[string]time.Time
}

// New builds the server and its routes.
func New(o Options) *Server {
	if o.Agents == nil {
		o.Agents = noAgents{}
	}
	if o.Providers == nil {
		o.Providers = StoreProviders{Store: o.Store}
	}
	if o.Connections == nil {
		o.Connections = noConnections{}
	}
	if o.Log == nil {
		o.Log = slog.Default()
	}
	s := &Server{Options: o, mux: http.NewServeMux(), started: time.Now(), seen: map[string]time.Time{}, glossary: voice.NewGlossary(o.Store)}
	s.routes()
	return s
}

// Handler returns the root handler.
func (s *Server) Handler() http.Handler { return s.recoverer(s.mux) }

type handlerFunc func(w http.ResponseWriter, r *http.Request) error

// public routes need no token.
func (s *Server) public(pattern string, h handlerFunc) {
	s.mux.Handle(pattern, s.wrap(h))
}

// device routes need a device token.
func (s *Server) device(pattern string, h handlerFunc) {
	s.mux.Handle(pattern, s.deviceAuth(s.wrap(h)))
}

// bot routes need a bot token.
func (s *Server) bot(pattern string, h handlerFunc) {
	s.mux.Handle(pattern, s.botAuth(s.wrap(h)))
}

// MountBot serves h under pattern with bot-token auth. For /mcp/bots/{id}
// paths the token must belong to that bot. Use it for the Acorn MCP server
// (internal/mcpx) and the connection gateway.
func (s *Server) MountBot(pattern string, h http.Handler) { s.mux.Handle(pattern, s.botAuth(h)) }

// MountDevice serves h under pattern with device-token auth.
func (s *Server) MountDevice(pattern string, h http.Handler) { s.mux.Handle(pattern, s.deviceAuth(h)) }

// MountPublic serves h under pattern without auth.
func (s *Server) MountPublic(pattern string, h http.Handler) { s.mux.Handle(pattern, h) }

func (s *Server) wrap(h handlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := h(w, r); err != nil {
			writeErr(w, r, err)
		}
	})
}

func (s *Server) recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				if v == http.ErrAbortHandler {
					panic(v)
				}
				s.Log.Error("api: panic", "path", r.URL.Path, "panic", v)
				writeErr(w, r, errf(500, "internal", "Something went wrong on the server.", "Try again."))
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func bearer(r *http.Request) string {
	if h := r.Header.Get("Authorization"); h != "" {
		if t, ok := strings.CutPrefix(h, "Bearer "); ok {
			return strings.TrimSpace(t)
		}
	}
	return ""
}

func (s *Server) deviceAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tok := bearer(r)
		if tok == "" && r.URL.Path == "/api/ws" {
			tok = r.URL.Query().Get("token")
		}
		if tok == "" {
			writeErr(w, r, errUnauthorized)
			return
		}
		d, err := s.Store.DeviceByTokenHash(r.Context(), auth.HashToken(tok))
		if err != nil {
			writeErr(w, r, errUnauthorized)
			return
		}
		s.touch(d.ID)
		next.ServeHTTP(w, r.WithContext(auth.WithDevice(r.Context(), d.ID)))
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
		tok := bearer(r)
		botID, session, err := s.BotTokens.Session(r.Context(), tok)
		if tok == "" || err != nil {
			writeErr(w, r, errf(401, "unauthorized", "Invalid bot token.", "The bot's session is out of date; it gets a new token on its next turn."))
			return
		}
		if rest, ok := strings.CutPrefix(r.URL.Path, "/mcp/bots/"); ok {
			if id, _, _ := strings.Cut(rest, "/"); id != botID {
				writeErr(w, r, errf(403, "forbidden", "This token belongs to another bot.", ""))
				return
			}
		}
		// Which session calls stands in its token; what the call says about
		// that does not count.
		engine.SetSession(r.Header, session)
		next.ServeHTTP(w, r.WithContext(auth.WithBot(r.Context(), botID)))
	})
}

func (s *Server) routes() {
	s.public("GET /api/info", s.info)
	s.public("POST /api/pair", s.pair)
	s.mux.HandleFunc("GET /connect", s.connectPage)
	s.mux.HandleFunc("GET /oauth/callback", func(w http.ResponseWriter, r *http.Request) { s.Connections.OAuthCallback(w, r) })

	s.device("GET /api/ws", s.ws)

	s.device("GET /api/devices", s.listDevices)
	s.device("DELETE /api/devices/{id}", s.deleteDevice)
	s.device("POST /api/devices/pairing-code", s.newPairingCode)
	s.device("PATCH /api/devices/me", s.patchMe)

	s.featureRoutes()
	s.chatListRoutes()
	s.upkeepRoutes()
	s.device("GET /api/bots", s.listBots)
	s.device("POST /api/bots", s.createBot)
	s.device("GET /api/bots/{id}", s.getBot)
	s.device("PATCH /api/bots/{id}", s.patchBot)
	s.device("DELETE /api/bots/{id}", s.deleteBot)
	s.device("POST /api/bots/{id}/brain", s.switchBrain)
	s.device("GET /api/bots/{id}/commands", s.botCommands)
	s.device("GET /api/bot-templates", s.templates)

	s.device("GET /api/groups", s.listGroups)
	s.device("POST /api/groups", s.createGroup)
	s.device("GET /api/groups/{id}", s.getGroup)
	s.device("PATCH /api/groups/{id}", s.patchGroup)
	s.device("DELETE /api/groups/{id}", s.deleteGroup)
	s.device("POST /api/groups/{id}/members", s.addGroupMember)
	s.device("DELETE /api/groups/{id}/members/{botId}", s.removeGroupMember)

	s.device("GET /api/tasks", s.listTasks)
	s.device("POST /api/tasks", s.startTask)
	s.device("POST /api/tasks/stop", s.stopTasks)
	s.device("GET /api/tasks/{id}", s.getTask)
	s.device("DELETE /api/tasks/{id}", s.deleteTask)
	s.device("POST /api/tasks/{id}/stop", s.stopTask)
	s.device("POST /api/tasks/{id}/retry", s.retryTask)

	s.device("GET /api/threads/{id}/items", s.listItems)
	s.device("POST /api/threads/{id}/messages", s.postMessage)
	s.device("POST /api/threads/{id}/cancel", s.cancelTurn)
	s.device("POST /api/threads/{id}/suggestion", s.suggestNext)
	s.device("POST /api/threads/{id}/read", s.markRead)
	s.device("DELETE /api/threads/{id}/queue/{itemId}", s.removeQueued)
	s.device("PATCH /api/threads/{id}/queue/{itemId}", s.editQueued)
	s.device("POST /api/threads/{id}/queue/{itemId}/send-now", s.sendQueuedNow)
	s.device("POST /api/threads/{id}/queue/{itemId}/steer", s.steerQueued)
	s.device("PUT /api/threads/{id}/queue", s.reorderQueue)
	s.device("POST /api/items/{id}/reactions", s.react)
	s.device("DELETE /api/items/{id}/reactions", s.react)
	s.device("POST /api/items/{id}/stop", s.stopWork)
	s.device("GET /api/search", s.search)
	s.device("POST /api/uploads", s.upload)
	s.device("GET /api/uploads/{id}", s.getUpload)

	s.device("GET /api/agents", s.listAgents)
	s.device("POST /api/agents/{id}/install", s.installAgent)
	s.device("POST /api/agents/{id}/update", s.updateAgent)
	s.device("POST /api/agents/check-updates", s.checkAgentUpdates)
	s.device("GET /api/agent-settings", s.getAgentSettings)
	s.device("PUT /api/agent-settings", s.putAgentSettings)
	s.device("PUT /api/favorite-models", s.putFavoriteModel)
	s.device("POST /api/agents/{id}/login", s.startLogin)
	s.device("POST /api/agents/{id}/logout", s.logout)
	s.device("DELETE /api/agents/{id}", s.uninstallAgent)
	s.device("GET /api/agents/{id}/models", s.agentModels)
	s.device("GET /api/login-flows/{id}", s.getLoginFlow)
	s.device("POST /api/login-flows/{id}/input", s.loginInput)
	s.device("DELETE /api/login-flows/{id}", s.cancelLogin)
	s.device("GET /api/providers", s.listProviders)
	s.device("PUT /api/providers/{id}", s.putProvider)
	s.device("DELETE /api/providers/{id}", s.deleteProvider)
	s.device("GET /api/providers/{id}/models", s.providerModels)
	s.device("GET /api/brains", s.brains)

	s.device("GET /api/bots/{id}/memories", s.listMemories)
	s.device("POST /api/bots/{id}/memories", s.createMemory)
	s.device("GET /api/memories/recent", s.recentMemories)
	s.device("POST /api/bots/{id}/forget", s.forgetEverywhere)
	s.device("PATCH /api/memories/{id}", s.patchMemory)
	s.device("DELETE /api/memories/{id}", s.deleteMemory)

	s.device("GET /api/routines", s.listRoutines)
	s.device("POST /api/routines", s.createRoutine)
	s.device("PATCH /api/routines/{id}", s.patchRoutine)
	s.device("DELETE /api/routines/{id}", s.deleteRoutine)
	s.device("POST /api/routines/{id}/run", s.runRoutine)
	s.device("GET /api/routines/{id}/runs", s.routineRuns)
	s.device("POST /api/routines/{id}/runs/{runId}/stop", s.stopRoutineRun)
	s.device("GET /api/routines/{id}/reports", s.routineReports)
	s.device("DELETE /api/routines/{id}/reports", s.forgetReports)
	s.device("POST /api/items/{id}/routine-suggestion", s.answerSuggestion)
	s.device("POST /api/items/{id}/sign-in/dismiss", s.dismissSignIn)
	s.device("GET /api/routines/{id}/triggers/{triggerId}/key", s.webhookKey)
	s.device("POST /api/routines/{id}/triggers/{triggerId}/key", s.newWebhookKey)
	s.device("PUT /api/routines/{id}/triggers/{triggerId}/signing-secret", s.setSigningSecret)
	s.device("DELETE /api/routines/{id}/triggers/{triggerId}/signing-secret", s.deleteSigningSecret)
	s.device("POST /api/routines/{id}/triggers/{triggerId}/check", s.checkWatch)
	s.public("POST /hooks/routines/{triggerId}", s.routineWebhook)
	s.public("POST /hooks/events/{triggerId}", s.eventWebhook)
	s.device("GET /api/event-sources", s.eventSources)
	s.device("GET /api/event-sources/mail-provider", s.mailProvider)
	s.device("POST /api/event-sources/sample", s.eventSample)
	s.device("POST /api/event-accounts", s.connectEventAccount)
	s.device("DELETE /api/event-accounts/{id}", s.deleteEventAccount)
	s.device("GET /api/event-accounts/{id}/options", s.eventOptions)

	s.device("GET /api/approvals", s.listApprovals)
	s.device("POST /api/approvals/{id}", s.decideApproval)
	s.device("POST /api/approvals/{id}/secret", s.saveRequestedSecret)
	s.device("POST /api/approvals/{id}/again", s.askAgain)
	s.device("POST /api/approvals/{id}/overrule", s.overruleApproval)
	s.device("GET /api/safety", s.getSafetySettings)
	s.device("PATCH /api/safety", s.patchSafetySettings)
	s.device("GET /api/decisions", s.listDecisions)
	s.device("GET /api/decisions/{id}", s.getDecision)
	s.device("POST /api/decisions/{id}/rule", s.ruleFromDecision)
	s.device("GET /api/approval-settings", s.getApprovalSettings)
	s.device("PATCH /api/approval-settings", s.patchApprovalSettings)
	s.device("GET /api/approval-rules", s.listRules)
	s.device("POST /api/approval-rules", s.createRule)
	s.device("PATCH /api/approval-rules/{id}", s.patchRule)
	s.device("DELETE /api/approval-rules/{id}", s.deleteRule)

	s.device("PUT /api/access", s.setAccess)
	s.device("GET /api/secrets", s.listSecrets)
	s.device("POST /api/secrets", s.createSecret)
	s.device("PATCH /api/secrets/{id}", s.patchSecret)
	s.device("DELETE /api/secrets/{id}", s.deleteSecret)

	s.device("GET /api/connections", s.listConnections)
	s.device("POST /api/connections", s.createConnection)
	s.device("PATCH /api/connections/{id}", s.patchConnection)
	s.device("DELETE /api/connections/{id}", s.deleteConnection)
	s.device("POST /api/connections/{id}/test", s.testConnection)
	s.device("POST /api/connections/{id}/oauth/start", s.startOAuth)
	s.device("POST /api/connections/oauth/finish", s.finishOAuth)
	s.device("GET /api/connection-catalog", s.catalog)

	s.device("GET /api/files", s.listFiles)
	s.device("GET /api/files/content", s.readFile)
	s.device("POST /api/files/find", s.findFiles)
	s.device("PUT /api/files/content", s.writeFile)
	s.device("DELETE /api/files", s.deleteFile)

	s.device("GET /api/skills", s.listSkills)
	s.device("POST /api/skills", s.createSkill)
	s.device("GET /api/skills/{name}", s.getSkill)
	s.device("PUT /api/skills/{name}", s.putSkill)
	s.device("DELETE /api/skills/{name}", s.deleteSkill)

	s.device("GET /api/pages", s.listPages)
	s.device("GET /api/pages/{id}", s.getPage)
	s.device("DELETE /api/pages/{id}", s.deletePage)
	s.device("GET /api/pages/{id}/versions", s.pageVersions)
	s.device("GET /api/pages/{id}/versions/{version}", s.pageVersion)
	s.device("POST /api/pages/{id}/restore", s.restorePage)
	s.pageDataRoutes()
	s.turnRoutes()

	s.device("GET /api/notifications", s.listNotifications)
	s.device("POST /api/notifications/read", s.readNotifications)

	s.voiceRoutes()
	s.linkRoutes()

	s.device("GET /api/usage", s.getUsage)
	s.device("GET /api/usage/limits", s.getLimits)

	s.bot("GET /api/internal/secrets", s.internalSecrets)
	s.bot("POST /api/internal/secrets/resolve", s.resolveSecrets)
	s.bot("POST /api/internal/tools/check", s.checkTool)

	s.mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeErr(w, r, errf(404, "not_found", "There is no such API endpoint.", "Update the app or the server so both speak the same protocol."))
	})
}

// --- server info and pairing ---

// Settings keys.
const (
	SettingServerName    = "server_name"
	SettingSetupComplete = "setup_complete"
)

func (s *Server) serverInfo(ctx context.Context) domain.ServerInfo {
	name, _ := s.Store.Setting(ctx, SettingServerName)
	if name == "" {
		name = "Acorn"
	}
	done, _ := s.Store.Setting(ctx, SettingSetupComplete)
	host, _ := os.Hostname()
	return domain.ServerInfo{Name: name, Version: Version, SetupComplete: done == "1", Hostname: host,
		OS: goruntime.GOOS, Arch: goruntime.GOARCH, DataDir: s.DataDir, UptimeSeconds: int64(time.Since(s.started).Seconds())}
}

// info answers anyone. Where the server runs is only for paired devices.
func (s *Server) info(w http.ResponseWriter, r *http.Request) error {
	in := s.serverInfo(r.Context())
	if tok := bearer(r); tok == "" {
		in.Hostname, in.OS, in.Arch, in.DataDir, in.UptimeSeconds = "", "", "", "", 0
	} else if _, err := s.Store.DeviceByTokenHash(r.Context(), auth.HashToken(tok)); err != nil {
		in.Hostname, in.OS, in.Arch, in.DataDir, in.UptimeSeconds = "", "", "", "", 0
	}
	writeJSON(w, 200, in)
	return nil
}

// tryPair counts a try before the code is looked up, so that tries sent
// together count, too: at most 10 a minute. A right code is taken off again.
func (s *Server) tryPair() (ok bool, right func()) {
	s.pairMu.Lock()
	defer s.pairMu.Unlock()
	now := time.Now()
	s.pairFail = slices.DeleteFunc(s.pairFail, func(t time.Time) bool { return now.Sub(t) >= time.Minute })
	if len(s.pairFail) >= 10 {
		return false, nil
	}
	s.pairFail = append(s.pairFail, now)
	return true, func() {
		s.pairMu.Lock()
		defer s.pairMu.Unlock()
		if i := slices.Index(s.pairFail, now); i >= 0 {
			s.pairFail = slices.Delete(s.pairFail, i, i+1)
		}
	}
}

func (s *Server) pair(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Code       string `json:"code"`
		DeviceName string `json:"deviceName"`
		Platform   string `json:"platform"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	code := strings.ReplaceAll(strings.TrimSpace(in.Code), " ", "")
	switch in.Platform {
	case domain.PlatformMacOS, domain.PlatformIOS, domain.PlatformCLI:
	default:
		return invalidErr("platform must be macos, ios or cli")
	}
	name := strings.TrimSpace(in.DeviceName)
	if name == "" {
		name = "My " + in.Platform
	}
	ctx := r.Context()
	right := func() {}
	// The code of a link is too long to guess, so wrong tries of somebody
	// else do not block it.
	if len(code) < 20 {
		ok, done := s.tryPair()
		if !ok {
			return errf(429, "too_many_attempts", "Too many wrong pairing codes.", "Wait a minute, then try again with a new code from \"acorn pair\".")
		}
		right = done
	}
	if err := s.Store.UsePairingCode(ctx, code, domain.Now()); err != nil {
		return errf(400, "invalid_code", "This pairing code is wrong or has expired.",
			"Run \"acorn pair\" on the server to get a new code. Codes work for 10 minutes.")
	}
	right()
	token, hash := auth.NewDeviceToken()
	now := domain.Now()
	d := domain.Device{ID: domain.NewID(), Name: name, Platform: in.Platform, CreatedAt: now, LastSeenAt: now}
	if err := s.Store.CreateDevice(ctx, d, hash); err != nil {
		return err
	}
	_ = s.Store.SetSetting(ctx, SettingSetupComplete, "1")
	writeJSON(w, 200, map[string]any{"token": token, "device": d, "server": s.serverInfo(ctx)})
	return nil
}

func (s *Server) listDevices(w http.ResponseWriter, r *http.Request) error {
	ds, err := s.Store.Devices(r.Context())
	if err != nil {
		return err
	}
	for i := range ds {
		ds[i].Online = s.Hub != nil && s.Hub.Online(ds[i].ID)
	}
	writeJSON(w, 200, ds)
	return nil
}

func (s *Server) deleteDevice(w http.ResponseWriter, r *http.Request) error {
	id := r.PathValue("id")
	if err := s.Store.DeleteDevice(r.Context(), id); err != nil {
		return toNotFound(err, "device")
	}
	if s.Hub != nil {
		s.Hub.Disconnect(id)
	}
	w.WriteHeader(204)
	return nil
}

// PairingCodeTTL is how long a pairing code works.
const PairingCodeTTL = 10 * time.Minute

// NewPairingCode stores and returns a fresh pairing code.
func NewPairingCode(ctx context.Context, st *store.Store) (string, time.Time, error) {
	_ = st.PrunePairingCodes(ctx, domain.Now())
	exp := domain.Now().Add(PairingCodeTTL)
	for range 10 {
		code := auth.NewPairingCode()
		if err := st.CreatePairingCode(ctx, code, exp); err == nil {
			return code, exp, nil
		}
	}
	return "", exp, errf(500, "internal", "Could not make a pairing code.", "Try again.")
}

func (s *Server) newPairingCode(w http.ResponseWriter, r *http.Request) error {
	code, exp, err := NewPairingCode(r.Context(), s.Store)
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]any{"code": code, "expiresAt": exp})
	return nil
}

func (s *Server) patchMe(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Name      *string                      `json:"name"`
		Computer  *domain.ComputerCapabilities `json:"computer"`
		PushToken *string                      `json:"pushToken"`
		// Timezone is the IANA zone of the device ("Europe/Berlin"). It
		// becomes the user's time zone: bots read clock times in it.
		Timezone *string `json:"timezone"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if in.Timezone != nil {
		if err := usertz.Set(r.Context(), s.Store, *in.Timezone); err != nil {
			return invalidErr(err.Error())
		}
	}
	id := auth.DeviceFrom(r.Context())
	d, err := s.Store.UpdateDevice(r.Context(), id, store.DevicePatch{Name: in.Name, Computer: in.Computer, PushToken: in.PushToken})
	if err != nil {
		return err
	}
	d.Online = s.Hub != nil && s.Hub.Online(d.ID)
	writeJSON(w, 200, d)
	return nil
}

func toNotFound(err error, thing string) error {
	if err == store.ErrNotFound {
		return notFoundErr(thing)
	}
	return err
}
