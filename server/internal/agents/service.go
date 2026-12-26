package agents

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"acorn/internal/acp"
	"acorn/internal/domain"
	"acorn/internal/runtime"
)

// Config configures the agent service.
type Config struct {
	// DataDir holds installs and caches (e.g. <data>/agents).
	DataDir string
	// AgentHome is the HOME agents run with for sign-in and probes; bot
	// homes link to its credential folders. Default: the server user's HOME.
	AgentHome string
	// Boxed says that bots run in the sandbox.
	Boxed bool
	// RegistryURL defaults to defaultRegistryURL. "-" means offline
	// (embedded snapshot and disk cache only).
	RegistryURL string
	HTTPClient  *http.Client
	// ClaudeAIConnections lets bots use the connections of the claude.ai
	// account that Claude Code is signed in with.
	ClaudeAIConnections bool
	// CodexConfig is the operator's own CODEX_CONFIG (JSON).
	CodexConfig   string
	ClientVersion string
	// AcornBin is the acorn program as bots see it, for agents that ask for
	// permission through a hook.
	AcornBin string
	// OnAgentUpdated is called when an agent's info changes (install
	// progress, auth, models). Becomes the WebSocket event agent.updated.
	OnAgentUpdated func(domain.AgentInfo)
	// OnLoginUpdated is called when a login flow changes (login.updated).
	OnLoginUpdated func(domain.LoginFlow)
	// Hosted: the server is run for its user by somebody else.
	Hosted bool
	// AutoUpdate says whether agents are updated without being asked.
	AutoUpdate func(context.Context) bool
	// OnUpdated is called when an agent runs on another version than before.
	OnUpdated func(id string)
	// ProbeTimeout bounds an auth/model probe (default 2 min).
	ProbeTimeout time.Duration
}

const claudeAgent = "claude-acp"

// DisplayName returns the agent's name from the registry (the id when
// unknown).
func (s *Service) DisplayName(ctx context.Context, id string) string {
	if a, ok := s.find(ctx, id); ok && a.Name != "" {
		return a.Name
	}
	return id
}

func notFound(id string) error {
	return &runtime.Problem{Code: "agent_not_found", Message: "There is no agent named " + id + ".", Status: 404}
}

func notInstalled(id string) error {
	return &runtime.Problem{Code: "agent_not_installed", Message: "The agent " + id + " is not installed.", Hint: "Install it under Settings › Brains.", Status: 409}
}

type agentState struct {
	installing    bool
	updating      bool
	updateError   string
	announced     string // the newer version the apps have heard of
	lastError     string
	auth          string
	authCheckedAt time.Time
	methods       []acp.AuthMethod
	models        []domain.ModelInfo
}

// Service manages ACP agents. Its methods match the agent endpoints of the
// client protocol.
type Service struct {
	hookMu    sync.Mutex
	hookKey   string
	hookState map[string]any

	cfg Config
	reg *registryCache

	logins *logins

	// Work beside the calls: see background.
	ctx  context.Context
	stop context.CancelFunc
	work sync.WaitGroup

	mu      sync.Mutex
	state   map[string]*agentState
	probing map[string]*probeRun

	// One update at a time: package managers are heavy.
	updateMu sync.Mutex
	// inUse counts who runs from an installed version's folder (update.go).
	useMu sync.Mutex
	inUse map[string]int
}

// NewService makes the service. It does not touch the network.
func NewService(cfg Config) (*Service, error) {
	if cfg.DataDir == "" {
		return nil, errors.New("agents: DataDir is required")
	}
	if cfg.AgentHome == "" {
		h, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		cfg.AgentHome = h
	}
	if cfg.RegistryURL == "" {
		cfg.RegistryURL = defaultRegistryURL
	}
	if cfg.RegistryURL == "-" {
		cfg.RegistryURL = ""
	}
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = &http.Client{Timeout: 10 * time.Minute}
	}
	if cfg.ProbeTimeout == 0 {
		cfg.ProbeTimeout = 2 * time.Minute
	}
	if err := os.MkdirAll(cfg.DataDir, 0o755); err != nil {
		return nil, err
	}
	s := &Service{
		cfg:     cfg,
		logins:  &logins{notify: cfg.OnLoginUpdated, flows: map[string]*loginProc{}},
		state:   map[string]*agentState{},
		probing: map[string]*probeRun{},
		inUse:   map[string]int{},
	}
	s.ctx, s.stop = context.WithCancel(context.Background())
	s.reg = &registryCache{url: cfg.RegistryURL, path: filepath.Join(cfg.DataDir, "registry.json"), client: cfg.HTTPClient, background: s.background}
	return s, nil
}

// AgentHome returns the agent home folder.
func (s *Service) AgentHome() string { return s.cfg.AgentHome }

// agentEnv is the environment for agent processes with HOME set.
func (s *Service) agentEnv(in *install, home string, extra ...map[string]string) []string {
	var layers []map[string]string
	if in != nil {
		layers = append(layers, in.Env)
	}
	layers = append(layers, map[string]string{"HOME": home})
	layers = append(layers, extra...)
	return acp.BuildEnv(os.Environ(), layers...)
}

// profileEnv is what a bot's agent process gets besides.
func (s *Service) profileEnv(id string) map[string]string {
	if env := profiles[id].Env; env != nil {
		return env(s.cfg)
	}
	return nil
}

// startAgent starts an agent without a session, to ask it something.
func (s *Service) startAgent(ctx context.Context, in *install, home, dir string, extra map[string]string) (*acp.Agent, error) {
	return acp.Start(ctx, acp.Command{Path: in.Command, Args: in.Args, Env: s.agentEnv(in, home, extra), Dir: dir},
		acp.StartOptions{ClientVer: s.cfg.ClientVersion})
}

func (s *Service) st(id string) *agentState {
	if s.state[id] == nil {
		s.state[id] = &agentState{}
		if b, err := os.ReadFile(filepath.Join(s.agentDir(id), "models.json")); err == nil {
			var m []domain.ModelInfo
			if json.Unmarshal(b, &m) == nil {
				s.state[id].models = m
			}
		}
	}
	return s.state[id]
}

func (s *Service) find(ctx context.Context, id string) (registryAgent, bool) {
	for _, a := range s.reg.get(ctx).Agents {
		if a.ID == id {
			return a, true
		}
	}
	return registryAgent{}, false
}

// List returns all agents, featured first. It does not start agents.
func (s *Service) List(ctx context.Context) []domain.AgentInfo {
	agents := append([]registryAgent(nil), s.reg.get(ctx).Agents...)
	sortAgents(agents)
	out := make([]domain.AgentInfo, 0, len(agents))
	for _, a := range agents {
		out = append(out, s.info(a))
	}
	return out
}

// Get returns one agent.
func (s *Service) Get(ctx context.Context, id string) (domain.AgentInfo, error) {
	a, ok := s.find(ctx, id)
	if !ok {
		return domain.AgentInfo{}, notFound(id)
	}
	return s.info(a), nil
}

func (s *Service) info(a registryAgent) domain.AgentInfo {
	in, installed := s.readInstall(a.ID)
	s.mu.Lock()
	st := s.st(a.ID)
	info := domain.AgentInfo{
		ID: a.ID, Name: a.Name, Description: a.Description, Version: a.Version,
		Installed: installed, Installing: st.installing, Featured: isFeatured(a.ID),
		AuthMethods: []domain.AuthMethod{}, Models: st.models,
	}
	if a.Icon != "" {
		info.Icon = strp(a.Icon)
	}
	if installed {
		info.InstalledVersion = in.Version
		info.UpdateAvailable = updatable(in, a)
		info.Updating = st.updating
		if st.updateError != "" {
			info.UpdateError = strp(st.updateError)
		}
	}
	for _, m := range st.methods {
		info.AuthMethods = append(info.AuthMethods, domain.AuthMethod{ID: m.ID, Name: m.Name, Description: m.Description})
	}
	if st.lastError != "" {
		info.LastError = strp(st.lastError)
	}
	auth := st.auth
	checked := st.authCheckedAt
	s.mu.Unlock()
	// A credential file only says "signed in" until the agent itself has
	// been asked: an agent can refuse an account whose file is still there
	// (Gemini CLI with a personal Google account). A file written after the
	// last check (a sign-in outside Acorn) counts again.
	if s.looksSignedIn(a.ID) && (auth != "required" || s.credNewerThan(a.ID, checked)) {
		auth = "ok"
	} else if auth == "" {
		auth = "unknown"
	}
	info.Auth = auth
	if info.Models == nil {
		info.Models = []domain.ModelInfo{}
	}
	info.Ready = installed && auth == "ok"
	return info
}

func (s *Service) notify(id string) {
	if s.cfg.OnAgentUpdated == nil {
		return
	}
	if info, err := s.Get(context.Background(), id); err == nil {
		s.cfg.OnAgentUpdated(info)
	}
}

func (s *Service) setError(id string, err error) {
	s.mu.Lock()
	if err == nil {
		s.st(id).lastError = ""
	} else {
		s.st(id).lastError = err.Error()
	}
	s.mu.Unlock()
}

// Install starts installing an agent in the background and returns at once.
// Progress is reported through OnAgentUpdated.
func (s *Service) Install(ctx context.Context, id string) error {
	a, ok := s.find(ctx, id)
	if !ok {
		return notFound(id)
	}
	s.mu.Lock()
	st := s.st(id)
	if st.installing || st.updating {
		s.mu.Unlock()
		return nil
	}
	st.installing = true
	st.lastError = ""
	s.mu.Unlock()
	s.background(func(ctx context.Context) { _ = s.install(ctx, a) })
	s.notify(id)
	return nil
}

// install installs an agent, and probes it.
func (s *Service) install(ctx context.Context, a registryAgent) error {
	_, err := s.installAgent(ctx, a, nil)
	s.mu.Lock()
	s.st(a.ID).installing = false
	s.mu.Unlock()
	s.setError(a.ID, err)
	s.notify(a.ID)
	if err != nil {
		return err
	}
	pctx, cancel := context.WithTimeout(ctx, s.cfg.ProbeTimeout)
	defer cancel()
	_, _ = s.probe(pctx, a.ID)
	return nil
}

// Uninstall removes an installed agent.
func (s *Service) Uninstall(ctx context.Context, id string) error {
	a, ok := s.find(ctx, id)
	if !ok {
		return notFound(id)
	}
	s.mu.Lock()
	busy := s.st(id).installing || s.st(id).updating
	s.mu.Unlock()
	if busy {
		return &runtime.Problem{Code: "install_running", Message: a.Name + " is being installed right now.", Hint: "Remove it when that is done.", Status: 409}
	}
	if err := os.RemoveAll(s.agentDir(id)); err != nil {
		return err
	}
	s.mu.Lock()
	delete(s.state, id)
	s.mu.Unlock()
	s.notify(id)
	return nil
}

// probeRun is a probe at work. Who wants another one of the same agent waits
// for it and gets what it found.
type probeRun struct {
	done   chan struct{}
	models []domain.ModelInfo
	err    error
}

// probe starts the agent with the agent home, opens a throwaway session,
// records auth status, auth methods and models, and returns the models.
func (s *Service) probe(ctx context.Context, id string) ([]domain.ModelInfo, error) {
	in, release, ok := s.use(id)
	if !ok {
		return nil, notInstalled(id)
	}
	defer release()
	s.mu.Lock()
	run := s.probing[id]
	if run != nil {
		s.mu.Unlock()
		select {
		case <-run.done:
			return run.models, run.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	run = &probeRun{done: make(chan struct{})}
	s.probing[id] = run
	s.mu.Unlock()

	run.models, run.err = s.askAgent(ctx, id, in)
	s.mu.Lock()
	delete(s.probing, id)
	s.mu.Unlock()
	close(run.done)
	return run.models, run.err
}

func (s *Service) askAgent(ctx context.Context, id string, in *install) ([]domain.ModelInfo, error) {
	dir := filepath.Join(s.agentDir(id), "probe")
	_ = os.MkdirAll(dir, 0o755)
	opts, err := s.runtimeOptions(ctx, id, in, s.cfg.AgentHome, nil, false)
	if err != nil {
		return nil, err
	}
	r := acp.New(runtime.Brain{Kind: runtime.BrainACP, AgentID: id}, opts)
	defer r.Close()
	_, _, err = r.Open(ctx, runtime.SessionConfig{BotID: "probe", WorkDir: dir}, nullHost{})
	var ae *acp.AuthRequiredError
	if errors.As(err, &ae) {
		_ = s.refused(ctx, id, ae)
		return nil, err
	}
	models, methods := r.Models(), r.AgentInfo().AuthMethods
	s.mu.Lock()
	st := s.st(id)
	if methods != nil { // nil: the agent did not come far enough to name them
		st.methods = methods
	}
	if len(models) > 0 {
		st.models = models
	}
	s.mu.Unlock()
	if err != nil {
		s.setAuth(id, "unknown", err.Error())
	} else {
		s.setAuth(id, "ok", "")
		if len(models) > 0 {
			b, _ := json.MarshalIndent(models, "", "  ")
			_ = os.WriteFile(filepath.Join(s.agentDir(id), "models.json"), b, 0o644)
		}
	}
	s.notify(id)
	return models, err
}

type nullHost struct{}

func (nullHost) Emit(runtime.Event) {}
func (nullHost) RequestPermission(context.Context, runtime.PermissionRequest) runtime.PermissionDecision {
	return runtime.PermissionDecision{Cancelled: true}
}

// runtimeOptions are for a session with env in home. limited: the user limited
// the bot's internet.
func (s *Service) runtimeOptions(ctx context.Context, id string, in *install, home string, env map[string]string, limited bool) (acp.Options, error) {
	p := profiles[id]
	more, command := s.profileEnv(id), ""
	if p.HookList != "" && s.cfg.AcornBin != "" {
		config := more["CODEX_CONFIG"]
		command = codexHookCommand(s.cfg.AcornBin)
		if state := s.codexHookState(ctx, in, config, command); state != nil {
			more["CODEX_CONFIG"] = withCodexHook(config, command, state)
		}
	}
	if limited {
		if err := limitEnv(id, more); err != nil {
			return acp.Options{}, err
		}
	}
	opts := acp.Options{
		HookList: p.HookList, HookCommand: command, SafeMode: p.SafeMode,
		AgentID:          id,
		Command:          acp.Command{Path: in.Command, Args: in.Args, Env: s.agentEnv(in, home, more)},
		ClientVersion:    s.cfg.ClientVersion,
		DefaultMode:      p.DefaultMode,
		MetaSystemPrompt: p.MetaSystemPrompt,
		SessionMeta:      p.SessionMeta,
		BareMeta:         p.BareMeta,
	}
	if p.AuthMethod != nil {
		opts.AuthMethodID = p.AuthMethod(home, env)
	}
	return opts, nil
}

// Models returns the agent's models, probing when none are known yet.
func (s *Service) Models(ctx context.Context, id string) ([]domain.ModelInfo, error) {
	if _, ok := s.find(ctx, id); !ok {
		return nil, notFound(id)
	}
	s.mu.Lock()
	models := s.st(id).models
	s.mu.Unlock()
	if len(models) > 0 {
		return models, nil
	}
	ctx, cancel := context.WithTimeout(ctx, s.cfg.ProbeTimeout)
	defer cancel()
	models, err := s.probe(ctx, id)
	var ae *acp.AuthRequiredError
	if errors.As(err, &ae) {
		return nil, &runtime.Problem{Code: "agent_auth_required", Message: "Sign in to this agent to see its models.", Status: 409}
	}
	return models, err
}

// background runs f beside the call. Close ends f and waits for it.
func (s *Service) background(f func(context.Context)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ctx.Err() == nil {
		s.work.Go(func() { f(s.ctx) })
	}
}

// Close ends installs, probes and sign-ins, and returns when they are over.
func (s *Service) Close() {
	s.mu.Lock()
	s.stop() // under the lock: nothing new starts once the wait begins
	s.mu.Unlock()
	s.logins.close()
	s.work.Wait()
}

// CheckInstalled probes, one after another, every installed agent whose
// sign-in has not been checked since the server started. The sign-in state
// lives in memory only, so without this an agent with no known credential
// file (Antigravity) stays "Installed" and out of the model picker after a
// restart, even when bots use it.
func (s *Service) CheckInstalled(ctx context.Context) {
	for _, id := range s.installed() {
		s.mu.Lock()
		checked := !s.st(id).authCheckedAt.IsZero()
		s.mu.Unlock()
		if checked {
			continue
		}
		pctx, cancel := context.WithTimeout(ctx, s.cfg.ProbeTimeout)
		_, _ = s.probe(pctx, id)
		cancel()
		if ctx.Err() != nil {
			return
		}
	}
}

// installed lists installed agent ids.
func (s *Service) installed() []string {
	entries, _ := os.ReadDir(s.cfg.DataDir)
	var ids []string
	for _, e := range entries {
		if e.IsDir() {
			if _, ok := s.readInstall(e.Name()); ok {
				ids = append(ids, e.Name())
			}
		}
	}
	sort.Strings(ids)
	return ids
}
