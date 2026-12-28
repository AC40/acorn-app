package app

import (
	"cmp"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	iofs "io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"time"

	"acorn/internal/acorntools"
	"acorn/internal/agents"
	"acorn/internal/api"
	"acorn/internal/appevents"
	"acorn/internal/apple"
	"acorn/internal/approvals"
	"acorn/internal/approvals/evidence"
	"acorn/internal/appsources"
	"acorn/internal/auth"
	"acorn/internal/backup"
	"acorn/internal/botfile"
	"acorn/internal/botlimits"
	"acorn/internal/bots"
	"acorn/internal/calendars"
	"acorn/internal/channels"
	"acorn/internal/chatlist"
	"acorn/internal/chief"
	"acorn/internal/computer"
	"acorn/internal/connections"
	"acorn/internal/diag"
	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/events"
	"acorn/internal/features"
	"acorn/internal/files"
	"acorn/internal/gateway"
	"acorn/internal/groups"
	"acorn/internal/linkpreview"
	"acorn/internal/mailaccounts"
	"acorn/internal/mcpx"
	"acorn/internal/meetings"
	"acorn/internal/meetings/stack"
	"acorn/internal/memory"
	"acorn/internal/native"
	"acorn/internal/notify"
	"acorn/internal/ntfy"
	"acorn/internal/outside"
	"acorn/internal/pages"
	"acorn/internal/routines"
	"acorn/internal/runtime"
	"acorn/internal/sandbox"
	"acorn/internal/senders"
	"acorn/internal/sites"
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

type Options struct {
	DataDir   string
	Addr      string
	BaseURL   string
	PublicURL string
	Domain    string
	Hosted    bool
	Sealer    store.Sealer
	Log       *slog.Logger
	Logs      *diag.Logs

	Factories []runtime.Factory

	Full              bool
	AgentHome         string
	RegistryURL       string
	SandboxMode       sandbox.Mode
	SandboxShowHome   bool
	SandboxHomeAllow  []string
	SandboxShowDocker bool
	TelegramURL       string
	SlackURL          string
	SkillsClient      *http.Client
}

func (o Options) addressClient() *http.Client {
	if o.SkillsClient != nil {
		return o.SkillsClient
	}
	return linkpreview.Client(2 * time.Minute)
}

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
	Groups    *groups.Service
	Tools     *acorntools.Provider
	BotTools  tools.Provider
	API       *api.Server
	Skills    *skills.Library
	Pages     *pages.Service
	Usage     *usage.Service
	Limits    *usage.LimitsService
	Prices    *usage.Prices
	Channels  *channels.Service
	ChatList  *chatlist.Service
	Trash     *trash.Service
	Backups   *backup.Service
	Meetings  *meetings.Service
	Ntfy      *ntfy.Service

	restart chan struct{}
	started time.Time

	stop  context.CancelFunc
	loops sync.WaitGroup

	Calendars *calendars.Service
	Mail      *mailaccounts.Service
	Chief     *chief.Service
	Sandbox   *sandbox.Sandbox
	BotLimits *botlimits.Service
	Sites     *sites.Service
	agentHome string

	AgentSvc    *agents.Service
	ProviderSvc *native.ProviderService
	Gateway     *gateway.Service
	MCP         *mcpx.Handler
	VoiceSup    *voice.Supervisor
	connections *connections.Service
	voice       *voice.Service
}

func BinDir(dataDir string) string { return filepath.Join(dataDir, "bin") }

func AgentsDir(dataDir string) string { return filepath.Join(dataDir, "agents") }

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

func SkillsDir(dataDir string) string { return filepath.Join(dataDir, "skills") }

const MasterKeyFile = vault.KeyFileName

func LoadMasterKey(dataDir string) (*vault.AESGCM, error) {
	if os.Getenv(vault.EnvMasterKey) == "" {
		if _, err := os.Stat(filepath.Join(dataDir, MasterKeyFile)); err != nil {
			return nil, err
		}
	}
	return vault.Load(dataDir)
}

func CreateMasterKey(dataDir string) error {
	path := filepath.Join(dataDir, MasterKeyFile)
	if _, err := os.Stat(path); err == nil {
		return fmt.Errorf("%s: %w", path, iofs.ErrExist)
	}
	_, err := vault.LoadKey(dataDir)
	return err
}

func DBPath(dataDir string) string { return filepath.Join(dataDir, "acorn.db") }

func New(ctx context.Context, o Options) (*App, error) {
	if o.Log == nil {
		o.Log = slog.Default()
	}
	if o.Logs == nil {
		o.Logs, _ = diag.NewLogs(io.Discard, slog.LevelInfo)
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
	a := &App{Opts: o, Store: st, started: time.Now()}
	if err := a.build(ctx); err != nil {
		_ = a.Close()
		return nil, err
	}
	return a, nil
}

func (a *App) build(ctx context.Context) error {
	eng := new(engine.Ref)
	if err := a.buildCore(ctx, eng); err != nil {
		return err
	}
	if err := a.buildHelpers(ctx, eng); err != nil {
		return err
	}
	if err := a.buildEngine(eng); err != nil {
		return err
	}
	if a.Opts.Full {
		if err := a.buildConnections(ctx); err != nil {
			return err
		}
		a.buildVoice()
	}
	a.buildAroundEngine()
	a.buildAPI()
	return nil
}

func (a *App) buildCore(ctx context.Context, eng *engine.Ref) error {
	o, st := a.Opts, a.Store
	keyHex, err := st.SetSettingIfMissing(ctx, "bot_token_key", auth.NewKey())
	if err != nil {
		return err
	}
	key, err := hex.DecodeString(keyHex)
	if err != nil {
		return errors.New("the bot token key in the database is damaged")
	}
	a.Bus = events.NewBus(8192)
	a.Hub = events.NewHub(a.Bus, o.Log)
	if last := backup.LastRestore(o.DataDir); last != nil && last.OK {
		a.Hub.LastRestoreID = last.At.UTC().Format(time.RFC3339Nano)
	}
	a.Writer = threads.New(st, a.Bus)
	a.Approvals = approvals.New(approvals.Deps{Store: st, Bus: a.Bus, Writer: a.Writer, Engine: eng, Scrub: scrubAll(st, o.Log), Log: o.Log})
	a.Memory = memory.New(st, a.Writer)
	a.Notify = notify.New(st, a.Bus)
	a.Files = files.New(o.DataDir)
	a.Computer = computer.New(a.Hub, st, o.Log)
	a.Tokens = auth.NewBotTokens(key, st)
	a.Skills = skills.New(SkillsDir(o.DataDir), a.Bus, o.addressClient())
	var brains usage.Brains
	if o.Full {
		brains = usage.Brains{Name: a.brainName, Recorded: a.recorded}
	}
	a.Prices = usage.NewPrices(usage.PriceDeps{URL: usage.PriceListURL, File: filepath.Join(o.DataDir, "prices.json"), Client: &http.Client{}, Log: o.Log,
		On: func(ctx context.Context) bool { return usage.PriceRefresh(ctx, st) }})
	a.Usage = usage.New(usage.Deps{Store: st, Prices: a.Prices, Zone: func(ctx context.Context) *time.Location { return usertz.Location(ctx, st) }, Brains: brains, Log: o.Log,
		Notify: func(ctx context.Context, botID, title, body string) error {
			_, err := a.Notify.Notify(ctx, botID, title, body, nil)
			return err
		}})
	return nil
}

func (a *App) buildHelpers(ctx context.Context, eng *engine.Ref) error {
	o, st := a.Opts, a.Store
	a.Calendars = calendars.New(calendars.Deps{Store: st, Bus: a.Bus, Log: o.Log})
	a.Apple = apple.New(apple.Deps{Store: st, Accounts: a.Calendars, Sender: a.Computer, Presence: a.Hub, Bus: a.Bus, Approvals: a.Approvals, Engine: eng, Log: o.Log})
	var err error
	a.Mail, err = mailaccounts.New(ctx, mailaccounts.Deps{Store: st, Bus: a.Bus, Notify: a.Notify, Approvals: a.Approvals, Engine: eng, Files: a.Files,
		DataDir: o.DataDir, Log: o.Log,
		Hidden: func(ctx context.Context, botID string) (func(time.Time, string) string, error) {
			h, err := a.Memory.Hidden(ctx, botID)
			return h.Text, err
		},
		Arrived: func(id string) {
			a.loops.Go(func() { a.Routines.EventsArrived(context.WithoutCancel(ctx), id) })
			a.Channels.MailArrived(id)
		}})
	if err != nil {
		return err
	}
	a.Apps = appsources.New(st, a.Apple, a.Mail)
	look := senders.New(st, a.Mail)
	a.Routines = routines.New(routines.Deps{Store: st, Bus: a.Bus, Notify: a.Notify, Engine: eng, Env: watchEnv{a}, Apps: a.Apps, PublicURL: o.PublicURL, Log: o.Log,
		Sender: func(ctx context.Context, account string, c domain.EventConfig, e appevents.Event) string {
			return look.Look(ctx, senders.Mail{Key: e.Key, From: e.Actor, To: e.Fields["to"], At: e.At, Account: account, Sent: a.Mail.HoldsSent(ctx, c.AccountID, c.Folder), Forged: e.Forged})
		}})
	a.Chief = chief.New(chief.Deps{Store: st, Engine: eng, Routines: a.Routines, Mail: a.Mail, Notify: a.Notify, Writer: a.Writer, Bus: a.Bus, Log: o.Log,
		Calendar: a.Apple.MayReadCalendar,
		Reading:  a.Approvals.Reading, Partner: look.Partner, Wrote: look.Wrote, FamiliarEnoughToAsk: look.FamiliarEnoughToAsk, MailDoes: a.mailDoes, UserMeans: a.userMeans, StillForgotten: a.Memory.StillForgotten, Marker: a.Approvals,
		MarkKept: func(ctx context.Context, botID, turnID, label string) {
			if _, ok := a.Approvals.ReadOutside(ctx, botID); ok {
				a.Approvals.MarkOutside(ctx, outside.Source{Kind: "history", Label: label, BotID: botID, TurnID: turnID})
			}
		}})
	a.Meetings = a.newMeetings(eng)
	return nil
}

func (a *App) buildEngine(eng *engine.Ref) error {
	o := a.Opts
	a.BotLimits = botlimits.New(botlimits.Config{Store: a.Store, DataDir: o.DataDir, Log: o.Log, Systemd: o.Full, Tell: func(ctx context.Context, e botlimits.Event) {
		if err := eng.PostLimit(ctx, e.BotID, string(e.Code), e.Text, e.Bot); err != nil {
			o.Log.Warn("limits: tell the user", "err", err)
		}
	}})
	cfg := engine.Config{Factories: o.Factories, Kept: a.Chief, BaseURL: o.BaseURL, ReviewDir: filepath.Join(o.DataDir, "review"), Extensions: []engine.Extension{a.Apple, a.Mail, a.Meetings, a.Chief}}
	if err := a.buildSandbox(&cfg); err != nil {
		return err
	}
	if o.Full {
		if err := a.buildBrains(&cfg); err != nil {
			return err
		}
	} else {
		a.Limits = a.newLimits(func(context.Context) []usage.Source { return nil })
	}
	a.Engine = engine.New(eng, engine.Deps{Store: a.Store, Bus: a.Bus, Writer: a.Writer, Approvals: a.Approvals, Memory: a.Memory,
		Files: a.Files, Tokens: a.Tokens, Routines: a.Routines, Skills: a.Skills, Usage: a.Usage, Notify: a.Notify,
		Sites: siteGate{a.Sites, a}, Spending: a.Usage, LimitNote: a.BotLimits.Note, Log: o.Log}, cfg)
	return nil
}

func (a *App) buildConnections(ctx context.Context) error {
	o := a.Opts
	dir := filepath.Join(o.DataDir, "connections")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	var err error
	a.connections, err = connections.New(ctx, connections.Deps{Store: a.Store, Bus: a.Bus, Tokens: a.Tokens, Approvals: a.Approvals, Engine: a.Engine,
		Writer: a.Writer, Notify: a.Notify, Routines: a.Routines, Log: o.Log},
		gateway.Options{PublicURL: o.PublicURL, Version: api.Version, StdioDir: dir, Logger: quiet(o.Log),
			T3Home: os.Getenv("ACORN_T3_HOME"), T3Access: os.Getenv("ACORN_T3_ACCESS")})
	if err != nil {
		return err
	}
	a.Gateway = a.connections.Gateway
	return nil
}

func (a *App) buildVoice() {
	if os.Getenv("ACORN_VOICE") == "off" {
		return
	}
	o := a.Opts
	sup, lk, secret, err := voice.NewSupervisor(voice.SupervisorOptions{Store: a.Store, DataDir: o.DataDir, AcornURL: o.BaseURL, Domain: o.Domain, Log: o.Log})
	if err != nil {
		o.Log.Warn("app: voice mode is off", "err", err)
		return
	}
	a.VoiceSup = sup
	a.voice = voice.New(voice.Deps{Store: a.Store, Engine: a.Engine, Bus: a.Bus, Log: o.Log, Approvals: a.Approvals, Usage: a.Usage}, lk, sup, secret)
}

func (a *App) buildAroundEngine() {
	o, st := a.Opts, a.Store
	a.Groups = groups.New(st, a.Bus, a.Approvals, a.Engine)
	a.Bots = bots.New(st, a.Bus, a.Files, a.Engine, a.Groups, a.Routines, a.Sites)
	a.Pages = pages.New(st, a.Bus, a.Writer, a.pageActions(), o.Log)
	a.ChatList = chatlist.New(st, a.Bus, o.Log)
	a.Trash = trash.New(st, a.Bus, a.Bots, a.Groups, a.Routines, a.Meetings, a.ChatList, o.Log)
	a.Backups = a.newBackups()
	a.Channels = channels.New(channels.Deps{Store: st, Bus: a.Bus, Engine: a.Engine, Approvals: a.Approvals, Files: a.Files,
		Log: o.Log, TelegramURL: o.TelegramURL, SlackURL: o.SlackURL, AppOnline: a.Apple.AppOnline, Mail: a.Mail})
	a.Ntfy = ntfy.New(ntfy.Deps{Store: st, Bus: a.Bus, Log: o.Log, AppOnline: a.Apple.AppOnline, Muted: a.ChatList.Muted, Scrub: scrubAll(st, o.Log)})
	a.Tools = acorntools.New(acorntools.Deps{Store: st, Engine: a.Engine, Memory: a.Memory, Bots: a.Bots, Groups: a.Groups,
		Routines: a.Routines, Apps: a.Apps, Notify: a.Notify, Approvals: a.Approvals, Computer: a.Computer, Files: a.Files, Skills: a.Skills,
		Threads: a.Writer, Usage: a.Usage, Limits: a.Limits, Pages: a.Pages,
		Extra: tools.Join(a.Channels.Tools(), a.Apple, a.Mail, a.Meetings)})
	a.BotTools = a.Tools.Guard(chief.Provider{S: a.Chief, Inner: a.Tools})
}

func (a *App) buildAPI() {
	o := a.Opts
	a.Hub.Handle("apple.status", a.Apple.HandleStatus)
	a.Hub.Handle("computer.response", a.Computer.HandleResponse)
	a.Hub.Handle("computer.status", a.Computer.HandleStatus)
	opts := api.Options{Store: a.Store, Bus: a.Bus, Hub: a.Hub, Engine: a.Engine, Bots: a.Bots, Groups: a.Groups, Approvals: a.Approvals,
		Memory: a.Memory, Routines: a.Routines, Apps: a.Apps, Notify: a.Notify, Files: a.Files, Computer: a.Computer, BotTokens: a.Tokens, Skills: a.Skills,
		Usage: a.Usage, Limits: a.Limits, BotLimits: a.BotLimits, Sites: a.Sites, Pages: a.Pages, ChatList: a.ChatList, Trash: a.Trash, Backups: a.Backups,
		Links:       linkpreview.New(a.Store, filepath.Join(o.DataDir, "link-previews"), evidence.New(a.Store, a.Files, a.Approvals, domain.Now).LinkIsPublic, o.Log),
		Voice:       a.voice,
		Doctor:      a.newDoctor(),
		Updates:     a.newUpdates(),
		Diagnostics: &api.Diagnostics{Logs: o.Logs, Text: a.diagnostics},
		BotFiles: botfile.New(botfile.Deps{Store: a.Store, Bots: a.Bots, Routines: a.Routines, Pages: a.Pages, Skills: a.Skills, Memory: a.Memory,
			Web: o.addressClient(), CanRun: a.Engine.CanRun}),
		FeatureChanged: a.featureChanged,
		DataDir:        o.DataDir, Addr: o.Addr, PublicURL: o.PublicURL, Log: o.Log}
	if o.Full {
		opts.Agents, opts.Providers, opts.Connections = a.AgentSvc, a.ProviderSvc, a.connections
	}
	a.API = api.New(opts)
	chh := a.Channels.Handler()
	a.API.MountDevice("/api/channels", chh)
	a.API.MountDevice("/api/channels/", chh)
	a.API.MountDevice("/api/apple", a.pokesChief(a.Apple.Handler()))
	a.API.MountDevice("/api/apple/", a.pokesChief(a.Apple.Handler()))
	a.API.MountDevice("/api/mail", a.pokesChief(a.Mail.Handler()))
	a.API.MountDevice("/api/mail/", a.pokesChief(a.Mail.Handler()))
	a.API.MountDevice("/api/calendars", a.pokesChief(a.Calendars.Handler()))
	a.API.MountDevice("/api/calendars/", a.pokesChief(a.Calendars.Handler()))
	a.API.MountDevice("/api/chief/", a.Chief.Handler())
	mh := a.Meetings.Handler()
	a.API.MountDevice("/api/meetings", mh)
	a.API.MountDevice("/api/meetings/", mh)
	a.API.MountDevice("/api/ntfy", a.Ntfy.Handler())
	a.API.MountDevice("/api/ntfy/", a.Ntfy.Handler())
	a.API.MountPublic(stack.CallbackPath, a.Meetings.Callback())
	if a.VoiceSup != nil && o.Domain != "" {
		p := callProxy(a.VoiceSup.LocalURL())
		a.API.MountPublic("/rtc", p)
		a.API.MountPublic("/rtc/", p)
	}
	if o.Full {
		a.MCP = mcpx.NewHandler(a.BotTools, a.connections.Authenticate, mcpx.Options{Version: api.Version, Logger: quiet(o.Log)})
		a.API.MountBot("/mcp/bots/{botId}", a.MCP)
		a.API.MountBot("/mcp/bots/{botId}/conn/{connId}", a.Gateway.Handler())
	}
}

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

func (a *App) buildSandbox(cfg *engine.Config) error {
	o := a.Opts
	mode := o.SandboxMode
	if o.Full {
		if err := linkSelf(o.DataDir); err != nil {
			o.Log.Warn("app: cannot link the acorn helper into the bin folder", "err", err)
		}
		cfg.BinDir = BinDir(o.DataDir)
	} else {
		mode = sandbox.ModeOff
	}
	home, err := serverHome()
	if err != nil {
		return err
	}
	agentHome := cmp.Or(o.AgentHome, home)
	readOnly := []string{AgentsDir(o.DataDir), BinDir(o.DataDir), SkillsDir(o.DataDir)}
	if exe, err := filepath.EvalSymlinks(filepath.Join(BinDir(o.DataDir), "acorn")); err == nil {
		readOnly = append(readOnly, exe)
	}
	a.Sandbox, err = sandbox.New(sandbox.Config{Mode: mode, DataDir: o.DataDir,
		HostHome: home, ShowHome: o.SandboxShowHome, HomeAllow: o.SandboxHomeAllow, ShowDocker: o.SandboxShowDocker,
		ReadOnly:  readOnly,
		ReadWrite: []string{a.Files.SharedDir()},
		AgentHome: agentHome, AgentDirs: agents.AgentDirs(), Helper: filepath.Join(BinDir(o.DataDir), "acorn"), Log: o.Log})
	if err != nil {
		return err
	}
	a.agentHome = agentHome
	a.Sites = a.newSites()
	return nil
}

func (a *App) buildBrains(cfg *engine.Config) error {
	o := a.Opts
	cfg.Sandbox = func(dir string) runtime.WrapFunc { return a.BotLimits.Wrap(dir, a.Sites.Wrap(dir)) }

	claudeAI, _ := strconv.ParseBool(os.Getenv("ENABLE_CLAUDEAI_MCP_SERVERS"))
	var err error
	a.AgentSvc, err = agents.NewService(agents.Config{
		DataDir: AgentsDir(o.DataDir), AgentHome: a.agentHome, Boxed: a.Sandbox.Active(), RegistryURL: o.RegistryURL, ClientVersion: api.Version,
		AcornBin:            filepath.Join(BinDir(o.DataDir), "acorn"),
		Hosted:              o.Hosted,
		ClaudeAIConnections: claudeAI, CodexConfig: os.Getenv("CODEX_CONFIG"),
		OnAgentUpdated: func(info domain.AgentInfo) { a.Bus.Publish(events.TypeAgentUpdated, info) },
		AutoUpdate:     func(ctx context.Context) bool { return api.AgentSettings(ctx, a.Store).AutoUpdate },
		OnUpdated:      func(id string) { a.brainBack(domain.Brain{Kind: runtime.BrainACP, AgentID: id}) },
		OnLoginUpdated: func(f domain.LoginFlow) {
			if f.State == domain.LoginSucceeded {
				a.brainBack(domain.Brain{Kind: runtime.BrainACP, AgentID: f.AgentID})
			}
			a.Bus.Publish(events.TypeLoginUpdated, f)
		},
	})
	if err != nil {
		return err
	}
	a.ProviderSvc = native.NewProviderService(keyStore{a.Store}, native.ServiceOptions{ClientVersion: api.Version, WindowOf: a.Prices.WindowOf, CheckVoice: voice.CheckKey,
		Runtime:   native.RuntimeOptions{PriceOf: a.priceOfCall, CheapBelow: a.Prices.CheapBelow, SearchKey: a.searchKey, MaySpend: a.Usage.MaySpend},
		OnChanged: func(id string) { a.brainBack(domain.Brain{Kind: runtime.BrainAPI, Provider: id}) }})
	a.Limits = a.newLimits(a.limitSources)
	cfg.Factories = append(slices.Clone(cfg.Factories), a.AgentSvc.Factory(), a.ProviderSvc.Factory())
	a.brainConfig(cfg)
	return nil
}

func serverHome() (string, error) {
	home, err := os.UserHomeDir()
	if err == nil {
		return home, nil
	}
	if u, uerr := user.Current(); uerr == nil && u.HomeDir != "" {
		return u.HomeDir, nil
	}
	return "", fmt.Errorf("the home folder of the server's user is not known, so it cannot be hidden from the bots: %w", err)
}

func (a *App) Start(ctx context.Context) error {
	started := time.Now()
	ctx, a.stop = context.WithCancel(ctx)
	if err := a.Engine.Start(ctx); err != nil {
		return err
	}
	if err := a.Mail.Start(ctx); err != nil {
		return err
	}
	if err := a.Channels.Start(ctx); err != nil {
		return err
	}
	if a.Opts.Full && a.Sandbox.Kind() == sandbox.ModeSeatbelt {
		a.serveKeychain(ctx)
	}
	loops := []func(context.Context){
		func(ctx context.Context) { a.Routines.Run(ctx, started) },
		func(ctx context.Context) { a.Notify.Run(ctx, a.Opts.Log) },
		a.Calendars.Run, a.Chief.Run, a.Trash.Run, a.Meetings.Run, a.Ntfy.Run, a.Approvals.RunSafety, a.Pages.FollowActions,
	}
	if a.Opts.Full {
		loops = append(loops, a.AgentSvc.CheckInstalled, a.AgentSvc.RunUpdates, a.API.Updates.Run, a.BotLimits.Run, a.Sandbox.RunSignIns,
			a.Backups.Run)
		if a.Opts.RegistryURL != "-" {
			loops = append(loops, a.Prices.Run)
		}
	}
	if a.VoiceSup != nil {
		loops = append(loops, a.VoiceSup.Run, a.voice.Run)
	}
	for _, run := range loops {
		a.loops.Go(func() { run(ctx) })
	}
	return nil
}

func (a *App) serveKeychain(ctx context.Context) {
	exe, err := filepath.EvalSymlinks(filepath.Join(BinDir(a.Opts.DataDir), "acorn"))
	if err == nil {
		err = (&sandbox.Keychain{AgentHome: a.agentHome}).Serve(ctx, a.Opts.DataDir, exe)
	}
	if err != nil {
		a.Opts.Log.Error("app: bots cannot use the Claude sign-in in the keychain", "err", err)
	}
}

func (a *App) Run(ctx context.Context) error {
	ln, err := net.Listen("tcp", a.Opts.Addr)
	if err != nil {
		return fmt.Errorf("cannot listen on %s: %w", a.Opts.Addr, err)
	}
	return a.Serve(ctx, ln)
}

func (a *App) Serve(ctx context.Context, ln net.Listener) error {
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	srv := &http.Server{Handler: a.API.Handler(), ReadHeaderTimeout: 15 * time.Second}
	var pub *front
	if a.Opts.Domain != "" {
		var err error
		if pub, err = newFront(a.Opts.Domain, a.Opts.DataDir, ":443", ":80", srv.Handler); err != nil {
			ln.Close()
			return err
		}
	}
	if err := a.Start(ctx); err != nil {
		ln.Close()
		return err
	}
	errc := make(chan error, 3)
	go func() { errc <- srv.Serve(ln) }()
	a.loops.Go(func() { a.serveContainers(ctx, srv.Handler) })
	servers := []*http.Server{srv}
	if pub != nil {
		pub.serve(ctx, a.Opts.Log, errc)
		servers = append(servers, pub.secure, pub.plain)
	}
	var why error
	select {
	case <-ctx.Done():
	case <-a.restart:
		why = ErrRestart
	case why = <-errc:
	}
	stop()
	a.Engine.Stop()
	a.API.EndStreams()
	closeServers(servers)
	return why
}

const lastRequests = 10 * time.Second

func closeServers(servers []*http.Server) {
	ctx, cancel := context.WithTimeout(context.Background(), lastRequests)
	defer cancel()
	var wg sync.WaitGroup
	for _, s := range servers {
		wg.Go(func() {
			if s.Shutdown(ctx) != nil {
				_ = s.Close()
			}
		})
	}
	wg.Wait()
}

const stopWait = voice.StopGrace + 2*time.Second

func (a *App) Close() error {
	if a.stop != nil {
		a.stop()
	}
	if a.Gateway != nil {
		a.Gateway.Close()
	}
	if a.AgentSvc != nil {
		a.AgentSvc.Close()
	}
	if a.Mail != nil {
		a.Mail.Close()
	}
	if a.Channels != nil {
		a.Channels.Close()
	}
	done := make(chan struct{})
	go func() { a.loops.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(stopWait):
		a.Opts.Log.Warn("app: background work did not end in time")
	}
	if a.BotLimits != nil {
		a.BotLimits.Close()
	}
	if a.Sites != nil {
		a.Sites.Close()
	}
	return a.Store.Close()
}
