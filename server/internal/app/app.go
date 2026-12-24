// Package app wires all server packages together. cmd/acorn uses it, and
// later integration plugs in runtime factories and services through Options.
package app

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	iofs "io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"time"

	"acorn/internal/acorntools"
	"acorn/internal/agents"
	"acorn/internal/api"
	"acorn/internal/appevents"
	"acorn/internal/apple"
	"acorn/internal/approvals"
	"acorn/internal/appsources"
	"acorn/internal/auth"
	"acorn/internal/backup"
	"acorn/internal/bots"
	"acorn/internal/channels"
	"acorn/internal/chatlist"
	"acorn/internal/chief"
	"acorn/internal/computer"
	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/events"
	"acorn/internal/features"
	"acorn/internal/files"
	"acorn/internal/gateway"
	"acorn/internal/mailaccounts"
	"acorn/internal/mcpx"
	"acorn/internal/meetings"
	"acorn/internal/memory"
	"acorn/internal/native"
	"acorn/internal/notify"
	"acorn/internal/outside"
	"acorn/internal/pages"
	"acorn/internal/routines"
	"acorn/internal/runtime"
	"acorn/internal/sandbox"
	"acorn/internal/senders"
	"acorn/internal/skills"
	"acorn/internal/store"
	"acorn/internal/threads"
	"acorn/internal/tools"
	"acorn/internal/trash"
	"acorn/internal/usage"
	"acorn/internal/usertz"
	"acorn/internal/vault"
	"acorn/internal/voice"
)

// Options configure the app.
type Options struct {
	DataDir string // absolute
	Addr    string // listen address, e.g. ":7777"
	// BaseURL is how agent processes on this machine reach the server.
	// Default: http://127.0.0.1:<port>.
	BaseURL string
	// PublicURL is how browsers and clients reach it (OAuth callback).
	PublicURL string
	// Domain makes the server answer https for this name on the ports 443
	// and 80, next to Addr. PublicURL is then https://<Domain>.
	Domain string
	// Hosted: somebody runs this server for its user (ACORN_HOSTED=1).
	Hosted bool
	Sealer store.Sealer
	Log    *slog.Logger

	Factories   []runtime.Factory
	Agents      api.AgentService
	Providers   api.ProviderService
	Connections api.ConnectionService
	Voice       *voice.Service

	// Full builds the real services (ACP agents, API-key providers, the MCP
	// gateway, the Acorn MCP endpoint, the sandbox, the bin folder) for the
	// fields above that are nil. acorn serve sets it; unit tests leave it
	// off so they stay offline.
	Full bool
	// AgentHome is the HOME agents sign in with (default: the server
	// user's HOME). Bot homes link to its credential folders.
	AgentHome string
	// RegistryURL overrides the ACP registry ("-" = offline snapshot).
	RegistryURL string
	// SandboxMode is auto | bwrap | off (ACORN_SANDBOX).
	SandboxMode string
	// SandboxShowHome lets bots read the server user's home folder
	// (ACORN_SANDBOX_HOME=show). By default it is hidden from them.
	SandboxShowHome bool
	// SandboxHomeAllow are more paths of that home to show to bots,
	// read-only (ACORN_SANDBOX_HOME_ALLOW).
	SandboxHomeAllow []string
	// TelegramURL overrides the Telegram Bot API address (tests).
	TelegramURL string
}

// App is a running server.
type App struct {
	Opts      Options
	Store     *store.Store
	Bus       *events.Bus
	Hub       *events.Hub
	Writer    *threads.Writer
	Approvals *approvals.Service
	Memory    *memory.Service
	Notify    *notify.Service
	Routines  *routines.Service
	Apps      *appsources.Service
	Files     *files.Manager
	Computer  *computer.Broker
	Apple     *apple.Service
	Tokens    *auth.BotTokens
	Engine    *engine.Engine
	Bots      *bots.Service
	Tools     *acorntools.Provider
	API       *api.Server
	Skills    *skills.Library
	Pages     *pages.Service
	Usage     *usage.Service
	Limits    *usage.LimitsService
	Channels  *channels.Service
	ChatList  *chatlist.Service
	Trash     *trash.Service
	Backups   *backup.Service
	Meetings  *meetings.Service

	restart chan struct{} // a prepared restore wants to go in

	// Set when Options.Full is on.
	AgentSvc    *agents.Service
	ProviderSvc *native.ProviderService
	Gateway     *gateway.Service
	Mail        *mailaccounts.Service
	Chief       *chief.Service
	MCP         *mcpx.Handler
	Sandbox     *sandbox.Sandbox
	VoiceSup    *voice.Supervisor // nil when voice mode is off (ACORN_VOICE=off)
}

// BinDir is the folder with the acorn helper CLI that starts every bot's
// PATH.
func BinDir(dataDir string) string { return filepath.Join(dataDir, "bin") }

// AgentsDir holds installed ACP agents.
func AgentsDir(dataDir string) string { return filepath.Join(dataDir, "agents") }

// linkSelf makes dataDir/bin/acorn a symlink to the running binary.
func linkSelf(dataDir string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if r, err := filepath.EvalSymlinks(exe); err == nil {
		exe = r
	}
	dir := BinDir(dataDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	link := filepath.Join(dir, "acorn")
	if cur, err := os.Readlink(link); err == nil && cur == exe {
		return nil
	}
	_ = os.Remove(link)
	return os.Symlink(exe, link)
}

// SkillsDir holds the skill library (one folder per skill). Bots read it.
func SkillsDir(dataDir string) string { return filepath.Join(dataDir, "skills") }

// MasterKeyFile is the vault key file in the data folder.
const MasterKeyFile = vault.KeyFileName

// LoadMasterKey returns the vault sealer: ACORN_MASTER_KEY (base64) or
// data/master.key. Unlike vault.Load it never creates a key; a missing key
// file returns an error that wraps os.ErrNotExist.
func LoadMasterKey(dataDir string) (*vault.AESGCM, error) {
	if os.Getenv(vault.EnvMasterKey) == "" {
		if _, err := os.Stat(filepath.Join(dataDir, MasterKeyFile)); err != nil {
			return nil, err
		}
	}
	return vault.Load(dataDir)
}

// CreateMasterKey makes data/master.key (mode 0600) in the vault format.
// It returns an error wrapping fs.ErrExist when the file is already there.
func CreateMasterKey(dataDir string) error {
	path := filepath.Join(dataDir, MasterKeyFile)
	if _, err := os.Stat(path); err == nil {
		return fmt.Errorf("%s: %w", path, iofs.ErrExist)
	}
	_, err := vault.LoadKey(dataDir) // creates the file when missing
	return err
}

// DBPath is where the database lives in a data folder.
func DBPath(dataDir string) string { return filepath.Join(dataDir, "acorn.db") }

// New opens the database and builds every service.
func New(ctx context.Context, o Options) (*App, error) {
	if o.Log == nil {
		o.Log = slog.Default()
	}
	if o.Addr == "" {
		o.Addr = ":7777"
	}
	if o.BaseURL == "" {
		_, port, err := net.SplitHostPort(o.Addr)
		if err != nil || port == "" {
			port = "7777"
		}
		o.BaseURL = "http://127.0.0.1:" + port
	}
	if err := os.MkdirAll(o.DataDir, 0o700); err != nil {
		return nil, fmt.Errorf("create data folder: %w", err)
	}
	st, err := store.Open(ctx, DBPath(o.DataDir), o.Sealer)
	if err != nil {
		return nil, err
	}
	keyHex, err := st.SetSettingIfMissing(ctx, "bot_token_key", auth.NewKey())
	if err != nil {
		st.Close()
		return nil, err
	}
	key, err := hex.DecodeString(keyHex)
	if err != nil {
		st.Close()
		return nil, errors.New("the bot token key in the database is damaged")
	}

	a := &App{Opts: o, Store: st}
	a.Bus = events.NewBus(8192)
	a.Hub = events.NewHub(a.Bus, o.Log)
	if last := backup.LastRestore(o.DataDir); last != nil && last.OK {
		a.Hub.RestoreID = last.At.UTC().Format(time.RFC3339Nano)
	}
	a.Writer = threads.New(st, a.Bus)
	a.Approvals = approvals.New(st, a.Bus, a.Writer, o.Log)
	a.Approvals.Safety.Scrub = scrubAll(st)
	outside.OnWrap(a.Approvals.MarkOutside)
	a.Memory = memory.New(st)
	a.Memory.Changed = func(ctx context.Context, it domain.Item) { _ = a.Writer.Update(ctx, &it) }
	a.Notify = notify.New(st, a.Bus)
	a.Routines = routines.New(st, a.Bus, a.Notify, o.Log)
	a.Files = files.New(o.DataDir)
	a.Computer = computer.New(a.Hub, st)
	a.Tokens = auth.NewBotTokens(key, st)
	a.Skills = skills.New(SkillsDir(o.DataDir), a.Bus)
	a.Pages = pages.New(st, a.Bus, a.Writer)
	a.Usage = usage.New(st, func(ctx context.Context) *time.Location { return usertz.Location(ctx, st) }, o.Log)

	a.Apple = apple.New(&apple.Service{Store: st, Sender: a.Computer, Presence: a.Hub, Bus: a.Bus, Approvals: a.Approvals, Log: o.Log})
	if a.Mail, err = mailaccounts.New(ctx, st, o.DataDir, o.Log); err != nil {
		st.Close()
		return nil, err
	}
	a.Mail.Bus, a.Mail.Notify, a.Mail.Approvals, a.Mail.Files = a.Bus, a.Notify, a.Approvals, a.Files
	a.Mail.Hidden = func(ctx context.Context, botID string) (func(time.Time, string) string, error) {
		h, err := a.Memory.Hidden(ctx, botID)
		return h.Text, err
	}
	a.Mail.Arrived = func(id string) { go a.Routines.EventsArrived(context.WithoutCancel(ctx), id) }
	a.Apps = appsources.New(st, a.Apple)
	a.Apps.Mail = a.Mail
	a.Routines.SetEventSource(a.Apps)
	look := &senders.Service{Store: st, History: a.Mail}
	a.Routines.SetSenderCheck(func(ctx context.Context, account string, c domain.EventConfig, e appevents.Event) string {
		return look.Look(ctx, senders.Mail{Key: e.Key, From: e.Actor, To: e.Fields["to"], At: e.At, Account: account, Sent: a.Mail.HoldsSent(ctx, c.AccountID, c.Folder), Forged: e.Forged})
	})
	a.Chief = chief.New(&chief.Service{Store: st, Routines: a.Routines, Mail: a.Mail, Notify: a.Notify, Writer: a.Writer, Bus: a.Bus, Log: o.Log,
		Calendar: func(ctx context.Context, botID string) bool {
			return slices.Contains(a.Apple.Grants(ctx, botID), apple.Calendar)
		},
		Reading: a.Approvals.Reading, Partner: look.Partner, Wrote: look.Wrote, Familiar: look.Familiar, MailDoes: a.mailDoes, UserMeans: a.userMeans, StillForgotten: a.Memory.StillForgotten,
		MarkKept: func(ctx context.Context, botID, turnID, label string) {
			if _, ok := a.Approvals.ReadOutside(ctx, botID); ok {
				a.Approvals.MarkOutside(ctx, outside.Source{Kind: "history", Label: label, BotID: botID, TurnID: turnID})
			}
		}})
	a.Meetings = a.newMeetings()
	ecfg := engine.Config{Kept: a.Chief, BaseURL: o.BaseURL, ReviewDir: filepath.Join(o.DataDir, "review"), SmallBrain: a.smallBrain, Extensions: []engine.Extension{a.Apple, a.Mail, a.Meetings, a.Chief}}
	var conns *connectionService
	if o.Full {
		a.brainConfig(&ecfg)
		if err := a.buildFull(&o, &ecfg); err != nil {
			st.Close()
			return nil, err
		}
		if o.Connections == nil {
			conns = &connectionService{st: st, bus: a.Bus, tokens: a.Tokens, appr: a.Approvals}
			gwDir := filepath.Join(o.DataDir, "connections")
			_ = os.MkdirAll(gwDir, 0o700)
			a.Gateway = gateway.New(gateway.Options{PublicURL: o.PublicURL, Version: api.Version, StdioDir: gwDir, Logger: quiet(o.Log),
				T3Home: os.Getenv("ACORN_T3_HOME"), T3Access: os.Getenv("ACORN_T3_ACCESS")}, conns.hooks())
			conns.gw = a.Gateway
			o.Connections = conns
		}
	}

	a.Engine = engine.New(engine.Deps{Store: st, Bus: a.Bus, Writer: a.Writer, Approvals: a.Approvals, Memory: a.Memory,
		Files: a.Files, Tokens: a.Tokens, Routines: a.Routines, Skills: a.Skills, Usage: a.Usage, Models: a.brainModels, Notify: a.Notify, Log: o.Log}, ecfg)
	if o.Full {
		a.Limits = a.newLimits()
	}
	if conns != nil {
		conns.eng = a.Engine
		conns.signIns = &signIns{st: st, writer: a.Writer, notify: a.Notify, rout: a.Routines, eng: a.Engine}
	}
	for _, f := range o.Factories {
		a.Engine.Register(f)
	}
	if o.Voice == nil && o.Full && os.Getenv("ACORN_VOICE") != "off" {
		sup, lk, secret, err := voice.NewSupervisor(voice.SupervisorOptions{DataDir: o.DataDir, AcornURL: o.BaseURL, Domain: o.Domain, Log: o.Log})
		if err != nil {
			o.Log.Warn("app: voice mode is off", "err", err)
		} else {
			a.VoiceSup = sup
			o.Voice = voice.New(voice.Deps{Store: st, Engine: a.Engine, Bus: a.Bus, Log: o.Log, Approvals: a.Approvals}, lk, sup, secret)
			sup.Wanted = o.Voice.Wanted
		}
	}
	a.Routines.SetEnqueuer(a.Engine)
	a.Routines.SetPublicURL(o.PublicURL)
	a.Routines.SetWatchEnv(watchEnv{a})
	a.Bots = bots.New(st, a.Bus, a.Files, a.Engine)
	a.Bots.Routines = a.Routines
	a.ChatList = chatlist.New(st, a.Bus, o.Log)
	a.Trash = trash.New(st, a.Bus, a.Bots, a.Engine, a.Routines, a.ChatList, o.Log)
	a.Trash.DropMeeting, a.Trash.MeetingBack = a.Meetings.Drop, a.Meetings.Restored
	a.Backups = a.newBackups()
	a.Channels = channels.New(channels.Deps{Store: st, Bus: a.Bus, Engine: a.Engine, Approvals: a.Approvals, Files: a.Files,
		Log: o.Log, TelegramURL: o.TelegramURL, AppOnline: a.Apple.AppOnline})
	a.Tools = acorntools.New(acorntools.Deps{Store: st, Memory: a.Memory, Bots: a.Bots, Messenger: a.Engine,
		Routines: a.Routines, Apps: a.Apps, Notify: a.Notify, Approvals: a.Approvals, Computer: a.Computer, Files: a.Files, Skills: a.Skills,
		Threads: a.Writer, Usage: a.Usage, Limits: a.Limits, Groups: a.Engine, Pages: a.Pages, Tasks: a.Engine, Sessions: a.Engine,
		Attach: a.Engine.AttachmentBlocks,
		Extra:  tools.Join(a.Channels.Tools(), a.Apple, a.Mail, a.Meetings)})
	a.Apple.Turn = a.Tools.TurnOf
	a.Chief.TurnOf, a.Chief.TellLater = a.Tools.TurnOf, a.Engine.TellLater
	a.Mail.TurnOf, a.Mail.Readers = a.Tools.TurnOf, a.Engine
	a.connectMeetings()
	a.Hub.Handle("apple.status", a.Apple.HandleStatus)
	a.addPageActions()
	a.Hub.Handle("computer.response", a.Computer.HandleResponse)
	a.Hub.Handle("computer.status", a.Computer.HandleStatus)
	a.API = api.New(api.Options{Store: st, Bus: a.Bus, Hub: a.Hub, Engine: a.Engine, Bots: a.Bots, Approvals: a.Approvals,
		Memory: a.Memory, Routines: a.Routines, Apps: a.Apps, Notify: a.Notify, Files: a.Files, Computer: a.Computer, BotTokens: a.Tokens, Skills: a.Skills,
		Usage: a.Usage, Limits: a.Limits, Pages: a.Pages, ChatList: a.ChatList, Trash: a.Trash, Backups: a.Backups,
		Links:  a.linkPreviews(filepath.Join(o.DataDir, "link-previews"), o.Log),
		Agents: o.Agents, Providers: o.Providers, Connections: o.Connections, Voice: o.Voice,
		FeatureChanged: a.featureChanged,
		DataDir:        o.DataDir, PublicURL: o.PublicURL, Log: o.Log})
	chh := a.Channels.Handler()
	a.API.MountDevice("/api/channels", chh)
	a.API.MountDevice("/api/channels/", chh)
	a.API.MountDevice("/api/apple", a.pokesChief(a.Apple.Handler()))
	a.API.MountDevice("/api/apple/", a.pokesChief(a.Apple.Handler()))
	a.API.MountDevice("/api/mail", a.pokesChief(a.Mail.Handler()))
	a.API.MountDevice("/api/mail/", a.pokesChief(a.Mail.Handler()))
	a.API.MountDevice("/api/chief/", a.Chief.Handler())
	mh := a.Meetings.Handler()
	a.API.MountDevice("/api/meetings", mh)
	a.API.MountDevice("/api/meetings/", mh)
	a.API.MountPublic(meetings.CallbackPath, a.Meetings.Callback())
	if a.VoiceSup != nil && o.Domain != "" {
		p := callProxy(a.VoiceSup.LocalURL())
		a.API.MountPublic("/rtc", p)
		a.API.MountPublic("/rtc/", p)
	}
	if o.Full {
		a.MCP = mcpx.NewHandler(chief.Provider{S: a.Chief, Inner: a.Tools}, conns.authenticateOr(a.Tokens), mcpx.Options{Version: api.Version, Logger: quiet(o.Log)})
		a.API.MountBot("/mcp/bots/{botId}", a.MCP)
		if a.Gateway != nil {
			a.API.MountBot("/mcp/bots/{botId}/conn/{connId}", a.Gateway.Handler())
		}
	}
	return a, nil
}

// featureChanged starts or stops what runs by itself.
func (a *App) featureChanged(feature string, on bool) {
	switch {
	case feature == features.Channels:
		a.Channels.FeatureChanged()
	case feature == features.Routines && on:
		if err := a.Routines.FeatureOn(context.Background()); err != nil {
			a.Opts.Log.Error("app: take the routines up again", "err", err)
		}
	}
}

// quiet passes only warnings and errors (the MCP SDK logs every session
// at info level).
func quiet(l *slog.Logger) *slog.Logger {
	return slog.New(minLevel{l.Handler(), slog.LevelWarn})
}

type minLevel struct {
	slog.Handler
	min slog.Level
}

func (m minLevel) Enabled(ctx context.Context, l slog.Level) bool {
	return l >= m.min && m.Handler.Enabled(ctx, l)
}

func (m minLevel) WithAttrs(a []slog.Attr) slog.Handler {
	return minLevel{m.Handler.WithAttrs(a), m.min}
}

func (m minLevel) WithGroup(n string) slog.Handler { return minLevel{m.Handler.WithGroup(n), m.min} }

// buildFull creates the sandbox, bin folder, agents and providers services
// and registers their runtime factories.
func (a *App) buildFull(o *Options, ecfg *engine.Config) error {
	if err := linkSelf(o.DataDir); err != nil {
		o.Log.Warn("app: cannot link the acorn helper into the bin folder", "err", err)
	}
	ecfg.BinDir = BinDir(o.DataDir)
	agentHome := o.AgentHome
	if agentHome == "" {
		agentHome, _ = os.UserHomeDir()
	}
	hostHome, _ := os.UserHomeDir()
	readOnly := []string{AgentsDir(o.DataDir), BinDir(o.DataDir), SkillsDir(o.DataDir)}
	if exe, err := filepath.EvalSymlinks(filepath.Join(BinDir(o.DataDir), "acorn")); err == nil {
		// The program behind the link may lie in a folder that is hidden.
		readOnly = append(readOnly, exe)
	}
	sb, err := sandbox.New(sandbox.Config{Mode: o.SandboxMode, DataDir: o.DataDir,
		HostHome: hostHome, ShowHome: o.SandboxShowHome, HomeAllow: o.SandboxHomeAllow,
		ReadOnly:  readOnly,
		ReadWrite: []string{a.Files.SharedDir()},
		AgentHome: agentHome, AgentShared: agents.SharedPaths(), AgentPrivate: agents.PrivatePaths,
		Log: o.Log})
	if err != nil {
		return err
	}
	a.Sandbox = sb
	ecfg.Sandbox = sb.For

	if o.Agents == nil {
		svc, err := agents.NewService(agents.Config{
			DataDir: AgentsDir(o.DataDir), AgentHome: o.AgentHome, RegistryURL: o.RegistryURL, ClientVersion: api.Version,
			AcornBin:       filepath.Join(BinDir(o.DataDir), "acorn"),
			Hosted:         o.Hosted,
			OnAgentUpdated: func(info agents.AgentInfo) { a.Bus.Publish(events.TypeAgentUpdated, convert[domain.AgentInfo](info)) },
			AutoUpdate:     func(ctx context.Context) bool { return api.AgentSettings(ctx, a.Store).AutoUpdate },
			OnUpdated:      func(id string) { a.brainBack("acp", id) },
			OnLoginUpdated: func(f agents.LoginFlow) {
				if f.State == agents.LoginSucceeded {
					a.brainBack("acp", f.AgentID)
				}
				a.Bus.Publish(events.TypeLoginUpdated, convert[domain.LoginFlow](f))
			},
		})
		if err != nil {
			return err
		}
		a.AgentSvc = svc
		o.Agents = agentService{svc}
		o.Factories = append(o.Factories, svc.Factory())
	}
	if o.Providers == nil {
		a.ProviderSvc = native.NewProviderService(keyStore{a.Store}, native.ServiceOptions{ClientVersion: api.Version})
		o.Providers = providerService{a.ProviderSvc, a.brainBack}
		o.Factories = append(o.Factories, a.ProviderSvc.Factory())
	}
	return nil
}

// authenticateOr returns the gateway's bot-token check, or one built from
// tokens when the gateway is not ours.
func (c *connectionService) authenticateOr(tokens *auth.BotTokens) mcpx.Authenticator {
	if c != nil {
		return c.authenticate
	}
	t := &connectionService{tokens: tokens}
	return t.authenticate
}

// Start starts the engine and scheduler (without HTTP).
func (a *App) Start(ctx context.Context) error {
	if err := a.Engine.Start(ctx); err != nil {
		return err
	}
	if err := a.Channels.Start(ctx); err != nil {
		return err
	}
	if err := a.Mail.Start(ctx); err != nil {
		return err
	}
	go a.Routines.Run(ctx)
	go a.Chief.Run(ctx)
	go a.ChatList.Run(ctx)
	go a.Trash.Run(ctx)
	go a.Meetings.Run(ctx)
	if a.Opts.Full { // else a full disk of the test machine makes notes
		go a.Backups.Run(ctx)
	}
	go a.Approvals.RunSafety(ctx)
	go a.Pages.FollowActions(ctx)
	if a.VoiceSup != nil {
		go a.VoiceSup.Run(ctx)
	}
	if a.AgentSvc != nil {
		go a.AgentSvc.CheckInstalled(ctx)
		go a.AgentSvc.RunUpdates(ctx)
	}
	return nil
}

// Run starts everything and serves HTTP until ctx ends.
func (a *App) Run(ctx context.Context) error {
	ln, err := net.Listen("tcp", a.Opts.Addr)
	if err != nil {
		return fmt.Errorf("cannot listen on %s: %w", a.Opts.Addr, err)
	}
	return a.Serve(ctx, ln)
}

// Serve is Run with a listener.
func (a *App) Serve(ctx context.Context, ln net.Listener) error {
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	srv := &http.Server{Handler: a.API.Handler(), ReadHeaderTimeout: 15 * time.Second}
	var pub *front
	if a.Opts.Domain != "" {
		var err error
		if pub, err = newFront(a.Opts.Domain, a.Opts.DataDir, srv.Handler); err != nil {
			ln.Close()
			return err
		}
	}
	if err := a.Start(ctx); err != nil {
		ln.Close()
		return err
	}
	errc := make(chan error, 3)
	again := false
	go func() { errc <- srv.Serve(ln) }()
	go a.serveContainers(ctx, srv.Handler)
	if pub != nil {
		pub.serve(ctx, a.Opts.Log, errc)
	}
	select {
	case <-ctx.Done():
	case <-a.restart:
		again = true
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			a.Engine.Stop()
			return err
		}
	}
	sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if pub != nil {
		_ = pub.shutdown(sctx)
	}
	_ = srv.Shutdown(sctx)
	a.Engine.Stop()
	if again {
		return ErrRestart
	}
	return nil
}

// Close stops connections and login flows and closes the database.
func (a *App) Close() error {
	if a.Gateway != nil {
		_ = a.Gateway.Close()
	}
	if a.AgentSvc != nil {
		a.AgentSvc.Close()
	}
	a.Mail.Close()
	return a.Store.Close()
}
