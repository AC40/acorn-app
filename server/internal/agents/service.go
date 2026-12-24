package agents

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"acorn/internal/acp"
	"acorn/internal/runtime"
)

// Config configures the agent service.
type Config struct {
	// DataDir holds installs and caches (e.g. <data>/agents).
	DataDir string
	// AgentHome is the HOME agents run with for sign-in and probes; bot
	// homes link to its credential folders. Default: the server user's HOME.
	AgentHome string
	// RegistryURL defaults to DefaultRegistryURL. "-" means offline
	// (embedded snapshot and disk cache only).
	RegistryURL string
	RegistryTTL time.Duration
	HTTPClient  *http.Client
	// Env is extra environment for every agent process, set by the
	// operator. Variables in acp.StrippedEnv only reach agents this way.
	Env           map[string]string
	ClientVersion string
	// AcornBin is the acorn program as bots see it, for agents that ask for
	// permission through a hook.
	AcornBin string
	// OnAgentUpdated is called when an agent's info changes (install
	// progress, auth, models). Becomes the WebSocket event agent.updated.
	OnAgentUpdated func(AgentInfo)
	// OnLoginUpdated is called when a login flow changes (login.updated).
	OnLoginUpdated func(LoginFlow)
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

// AgentInfo mirrors the protocol type AgentInfo.
type AgentInfo struct {
	ID          string          `json:"id"`
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Icon        *string         `json:"icon"`
	Version     string          `json:"version"`
	Installed   bool            `json:"installed"`
	Installing  bool            `json:"installing"`
	Auth        string          `json:"auth"` // ok|required|unknown
	AuthMethods []AuthMethod    `json:"authMethods"`
	Ready       bool            `json:"ready"`
	Featured    bool            `json:"featured"`
	Models      []acp.ModelInfo `json:"models"`
	LastError   *string         `json:"lastError"`
	// Version is the newest one in the registry; InstalledVersion is the one
	// bots run on ("" when the agent is not installed).
	InstalledVersion string `json:"installedVersion"`
	UpdateAvailable  bool   `json:"updateAvailable"`
	Updating         bool   `json:"updating"`
	// UpdateError says why the last update did not work. The agent goes on
	// with the version it has.
	UpdateError *string `json:"updateError"`
	Website     string  `json:"website,omitempty"`
}

// AuthMethod mirrors the protocol auth method entry.
type AuthMethod struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

// Error is a service error with a code and texts for people.
type Error struct {
	Code    string
	Message string
	Hint    string
	Status  int
}

func (e *Error) Error() string {
	if e.Hint != "" {
		return e.Message + " " + e.Hint
	}
	return e.Message
}

// UserCode, UserMessage and UserHint implement runtime.UserError.
func (e *Error) UserCode() string    { return e.Code }
func (e *Error) UserMessage() string { return e.Message }
func (e *Error) UserHint() string    { return e.Hint }

// DisplayName returns the agent's name from the registry (the id when
// unknown).
func (s *Service) DisplayName(ctx context.Context, id string) string {
	if a, ok := s.find(ctx, id); ok && a.Name != "" {
		return a.Name
	}
	return id
}

// AuthRequiredError is the error for an agent that is not signed in on the
// server.
func (s *Service) AuthRequiredError(ctx context.Context, id string) *Error {
	name := s.DisplayName(ctx, id)
	s.mu.Lock()
	said := s.st(id).lastError
	s.mu.Unlock()
	if said != "" && agentSays(said) {
		// The agent said why (for example that it no longer takes this kind of account).
		return &Error{Code: "agent_auth_required", Status: 409,
			Message: name + " won't start: " + said,
			Hint:    "Switch this bot to another brain, or sign in to " + name + " with another account in Settings › Brains."}
	}
	return &Error{Code: "agent_auth_required", Status: 409,
		Message: name + " isn't signed in on the server.",
		Hint:    "Open Settings › Brains and sign in, or switch this bot to another brain."}
}

func notFound(id string) error {
	return &Error{Code: "agent_not_found", Message: "There is no agent named " + id + ".", Status: 404}
}

func notInstalled(id string) error {
	return &Error{Code: "agent_not_installed", Message: "The agent " + id + " is not installed.", Hint: "Install it under Settings › Brains.", Status: 409}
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
	models        []acp.ModelInfo
	modelsAt      time.Time
}

// Service manages ACP agents. Its methods match the agent endpoints of the
// client protocol.
type Service struct {
	hookMu    sync.Mutex
	hookKey   string
	hookState map[string]any

	cfg Config
	reg *registryCache

	mu       sync.Mutex
	registry *Registry
	regAt    time.Time
	state    map[string]*agentState
	logins   map[string]*loginProc
	byAgent  map[string]string // agentID → active login id
	probing  map[string]chan struct{}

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
		cfg.RegistryURL = DefaultRegistryURL
	}
	if cfg.RegistryURL == "-" {
		cfg.RegistryURL = ""
	}
	if cfg.RegistryTTL == 0 {
		cfg.RegistryTTL = 6 * time.Hour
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
		reg:     &registryCache{url: cfg.RegistryURL, path: filepath.Join(cfg.DataDir, "registry.json"), ttl: cfg.RegistryTTL, client: cfg.HTTPClient},
		state:   map[string]*agentState{},
		logins:  map[string]*loginProc{},
		byAgent: map[string]string{},
		probing: map[string]chan struct{}{},
		inUse:   map[string]int{},
	}
	return s, nil
}

// AgentHome returns the agent home folder.
func (s *Service) AgentHome() string { return s.cfg.AgentHome }

func (s *Service) httpClient() *http.Client { return s.cfg.HTTPClient }

// toolEnv is the environment for npm/uv/tar runs.
func (s *Service) toolEnv() []string {
	return acp.BuildEnv(os.Environ(), s.cfg.Env)
}

// agentEnv is the environment for agent processes with HOME set.
func (s *Service) agentEnv(in *Install, home string, extra ...map[string]string) []string {
	layers := []map[string]string{s.cfg.Env}
	if in != nil {
		layers = append(layers, in.Env)
	}
	layers = append(layers, map[string]string{"HOME": home})
	layers = append(layers, extra...)
	return acp.BuildEnv(os.Environ(), layers...)
}

func (s *Service) st(id string) *agentState {
	if s.state[id] == nil {
		s.state[id] = &agentState{}
		if b, err := os.ReadFile(filepath.Join(s.agentDir(id), "models.json")); err == nil {
			var m []acp.ModelInfo
			if json.Unmarshal(b, &m) == nil {
				s.state[id].models = m
			}
		}
	}
	return s.state[id]
}

// Registry returns the registry (network at most every RegistryTTL).
func (s *Service) Registry(ctx context.Context) *Registry {
	s.mu.Lock()
	if s.registry != nil && time.Since(s.regAt) < s.cfg.RegistryTTL {
		r := s.registry
		s.mu.Unlock()
		return r
	}
	s.mu.Unlock()
	r, _ := s.reg.load(ctx, false)
	s.mu.Lock()
	s.registry, s.regAt = r, time.Now()
	s.mu.Unlock()
	return r
}

// RefreshRegistry forces a registry download.
func (s *Service) RefreshRegistry(ctx context.Context) (string, error) {
	r, src := s.reg.load(ctx, true)
	s.mu.Lock()
	s.registry, s.regAt = r, time.Now()
	s.mu.Unlock()
	return src, nil
}

func (s *Service) find(ctx context.Context, id string) (RegistryAgent, bool) {
	for _, a := range s.Registry(ctx).Agents {
		if a.ID == id {
			return a, true
		}
	}
	return RegistryAgent{}, false
}

// List returns all agents, featured first. It does not start agents.
func (s *Service) List(ctx context.Context) ([]AgentInfo, error) {
	agents := append([]RegistryAgent(nil), s.Registry(ctx).Agents...)
	sortAgents(agents)
	out := make([]AgentInfo, 0, len(agents))
	for _, a := range agents {
		out = append(out, s.info(a))
	}
	return out, nil
}

// Get returns one agent.
func (s *Service) Get(ctx context.Context, id string) (AgentInfo, error) {
	a, ok := s.find(ctx, id)
	if !ok {
		return AgentInfo{}, notFound(id)
	}
	return s.info(a), nil
}

func (s *Service) info(a RegistryAgent) AgentInfo {
	in, installed := s.readInstall(a.ID)
	s.mu.Lock()
	st := s.st(a.ID)
	info := AgentInfo{
		ID: a.ID, Name: a.Name, Description: a.Description, Version: a.Version,
		Installed: installed, Installing: st.installing, Featured: isFeatured(a.ID),
		Website: a.Website, AuthMethods: []AuthMethod{}, Models: st.models,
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
		info.AuthMethods = append(info.AuthMethods, AuthMethod{ID: m.ID, Name: m.Name, Description: m.Description})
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
	if quick := s.quickAuth(a.ID); quick == "ok" && (auth != "required" || s.credNewerThan(a.ID, checked)) {
		auth = "ok"
	} else if auth == "" {
		auth = quick
	}
	if auth == "" {
		auth = "unknown"
	}
	info.Auth = auth
	if info.Models == nil {
		info.Models = []acp.ModelInfo{}
	}
	info.Ready = installed && auth == "ok"
	return info
}

// credNewerThan reports whether a credential file of the agent changed after t.
func (s *Service) credNewerThan(id string, t time.Time) bool {
	p, ok := profiles[id]
	if !ok {
		return false
	}
	for _, f := range p.CredFiles {
		if st, err := os.Stat(filepath.Join(s.cfg.AgentHome, f)); err == nil && st.ModTime().After(t) {
			return true
		}
	}
	return false
}

// agentSays reports whether an auth error carries the agent's own
// explanation rather than a bare "authentication required".
func agentSays(msg string) bool {
	m := strings.ToLower(msg)
	return len(m) > 60 && !strings.Contains(m, "nobody is signed in")
}

// quickAuth checks credential files and env keys without starting the
// agent. Returns "ok" or "" (unknown).
func (s *Service) quickAuth(id string) string {
	p, ok := profiles[id]
	if !ok {
		return ""
	}
	if envHasAny(p.EnvKeys, s.cfg.Env) {
		return "ok"
	}
	if c := p.credCheck(s.cfg.AgentHome); c != nil && c() {
		return "ok"
	}
	return ""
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

// Install starts installing an agent in the background and returns at
// once (installing=true). Progress is reported through OnAgentUpdated.
func (s *Service) Install(ctx context.Context, id string) (AgentInfo, error) {
	a, ok := s.find(ctx, id)
	if !ok {
		return AgentInfo{}, notFound(id)
	}
	s.mu.Lock()
	st := s.st(id)
	if st.installing || st.updating {
		s.mu.Unlock()
		return s.info(a), nil
	}
	st.installing = true
	st.lastError = ""
	s.mu.Unlock()
	go func() {
		_ = s.install(context.Background(), a)
	}()
	info := s.info(a)
	if s.cfg.OnAgentUpdated != nil {
		s.cfg.OnAgentUpdated(info)
	}
	return info, nil
}

// InstallWait installs an agent and waits until it is done, including the
// first auth/model probe.
func (s *Service) InstallWait(ctx context.Context, id string) (AgentInfo, error) {
	a, ok := s.find(ctx, id)
	if !ok {
		return AgentInfo{}, notFound(id)
	}
	s.mu.Lock()
	st := s.st(id)
	if st.installing || st.updating {
		s.mu.Unlock()
		return AgentInfo{}, &Error{Code: "install_running", Message: "An install of " + a.Name + " is already running.", Status: 409}
	}
	st.installing = true
	s.mu.Unlock()
	err := s.install(ctx, a)
	return s.info(a), err
}

func (s *Service) install(ctx context.Context, a RegistryAgent) error {
	_, err := s.installAgent(ctx, a, nil, nil)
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
	_, _ = s.Probe(pctx, a.ID)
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
		return &Error{Code: "install_running", Message: a.Name + " is being installed right now.", Hint: "Remove it when that is done.", Status: 409}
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

// ProbeResult is what a probe learned.
type ProbeResult struct {
	Auth    string // ok|required|unknown
	Methods []acp.AuthMethod
	Models  []acp.ModelInfo
	Err     error
}

// Probe starts the agent with the agent home, opens a throwaway session,
// and records auth status, auth methods and models.
func (s *Service) Probe(ctx context.Context, id string) (ProbeResult, error) {
	in, release, ok := s.use(id)
	if !ok {
		return ProbeResult{}, notInstalled(id)
	}
	defer release()
	// One probe per agent at a time.
	s.mu.Lock()
	if ch := s.probing[id]; ch != nil {
		s.mu.Unlock()
		select {
		case <-ch:
		case <-ctx.Done():
			return ProbeResult{}, ctx.Err()
		}
		s.mu.Lock()
		st := s.st(id)
		res := ProbeResult{Auth: st.auth, Methods: st.methods, Models: st.models}
		s.mu.Unlock()
		return res, nil
	}
	ch := make(chan struct{})
	s.probing[id] = ch
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.probing, id)
		s.mu.Unlock()
		close(ch)
	}()

	res := s.probe(ctx, id, in)
	s.mu.Lock()
	st := s.st(id)
	if res.Auth != "" {
		st.auth = res.Auth
		st.authCheckedAt = time.Now()
	}
	if res.Methods != nil {
		st.methods = res.Methods
	}
	if len(res.Models) > 0 {
		st.models = res.Models
		st.modelsAt = time.Now()
	}
	var ae *acp.AuthRequiredError
	switch {
	case res.Err != nil && res.Auth != "required":
		st.lastError = res.Err.Error()
	case errors.As(res.Err, &ae) && ae.Err != nil && agentSays(ae.Err.Error()):
		// The agent explains why it will not start: keep its words, so
		// the apps can show them instead of a plain "sign in".
		st.lastError = ae.Err.Error()
	default:
		st.lastError = ""
	}
	s.mu.Unlock()
	if len(res.Models) > 0 {
		b, _ := json.MarshalIndent(res.Models, "", "  ")
		_ = os.WriteFile(filepath.Join(s.agentDir(id), "models.json"), b, 0o644)
	}
	s.notify(id)
	return res, res.Err
}

type nullHost struct{}

func (nullHost) Emit(runtime.Event) {}
func (nullHost) RequestPermission(context.Context, runtime.PermissionRequest) runtime.PermissionDecision {
	return runtime.PermissionDecision{Cancelled: true}
}

func (s *Service) runtimeOptions(id string, in *Install, home string, env map[string]string) acp.Options {
	p := profiles[id]
	more, command := p.Env, ""
	if p.HookList != "" && s.cfg.AcornBin != "" {
		config := p.Env["CODEX_CONFIG"]
		command = codexHookCommand(s.cfg.AcornBin)
		if state := s.codexHookState(in, config, command); state != nil {
			more = maps.Clone(p.Env)
			more["CODEX_CONFIG"] = withCodexHook(config, command, state)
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
		merged := map[string]string{}
		for k, v := range s.cfg.Env {
			merged[k] = v
		}
		for k, v := range env {
			merged[k] = v
		}
		opts.AuthMethodID = p.AuthMethod(home, merged)
	}
	return opts
}

func (s *Service) probe(ctx context.Context, id string, in *Install) ProbeResult {
	dir := filepath.Join(s.agentDir(id), "probe")
	_ = os.MkdirAll(dir, 0o755)
	r := acp.New(runtime.Brain{Kind: "acp", AgentID: id}, s.runtimeOptions(id, in, s.cfg.AgentHome, nil))
	_, _, err := r.Open(ctx, runtime.SessionConfig{BotID: "probe", WorkDir: dir}, nullHost{})
	defer r.Close()
	res := ProbeResult{Methods: r.AgentInfo().AuthMethods}
	if res.Methods == nil {
		res.Methods = []acp.AuthMethod{}
	}
	var ae *acp.AuthRequiredError
	switch {
	case errors.As(err, &ae):
		res.Auth = "required"
		res.Methods = ae.Methods
		res.Err = err
	case err != nil:
		res.Auth = "unknown"
		res.Err = err
	default:
		res.Auth = "ok"
		res.Models = r.Models()
	}
	return res
}

// Models returns the agent's models, probing when nothing is cached or
// refresh is set.
func (s *Service) Models(ctx context.Context, id string, refresh bool) ([]acp.ModelInfo, error) {
	if _, ok := s.find(ctx, id); !ok {
		return nil, notFound(id)
	}
	s.mu.Lock()
	models := s.st(id).models
	s.mu.Unlock()
	if len(models) > 0 && !refresh {
		return models, nil
	}
	pctx, cancel := context.WithTimeout(ctx, s.cfg.ProbeTimeout)
	defer cancel()
	res, err := s.Probe(pctx, id)
	if err != nil {
		var ae *acp.AuthRequiredError
		if errors.As(err, &ae) {
			return nil, &Error{Code: "agent_auth_required", Message: "Sign in to this agent to see its models.", Status: 409}
		}
		return nil, err
	}
	if res.Models == nil {
		return []acp.ModelInfo{}, nil
	}
	return res.Models, nil
}

// RefreshAuth re-checks the sign-in by probing the agent.
func (s *Service) RefreshAuth(ctx context.Context, id string) (AgentInfo, error) {
	pctx, cancel := context.WithTimeout(ctx, s.cfg.ProbeTimeout)
	defer cancel()
	_, err := s.Probe(pctx, id)
	info, gerr := s.Get(ctx, id)
	if gerr != nil {
		return info, gerr
	}
	var ae *acp.AuthRequiredError
	if errors.As(err, &ae) {
		err = nil
	}
	return info, err
}

// Login flows.

func newID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return "lf_" + hex.EncodeToString(b)
}

// StartLogin starts a sign-in flow for the agent in a PTY on the server.
// methodID picks an ACP auth method; "" picks the best one.
func (s *Service) StartLogin(ctx context.Context, agentID, methodID string) (LoginFlow, error) {
	if _, ok := s.find(ctx, agentID); !ok {
		return LoginFlow{}, notFound(agentID)
	}
	if s.cfg.Hosted && agentID == claudeAgent {
		// Anthropic lets nobody offer the Claude subscription sign-in in a
		// product for others (code.claude.com/docs/en/legal-and-compliance).
		return LoginFlow{}, &Error{Code: "login_not_offered", Message: "A hosted Acorn cannot sign in to a Claude subscription.",
			Hint: "Add an Anthropic API key under Settings › Brains, and choose it as the brain of your bots.", Status: 403}
	}
	in, release, ok := s.use(agentID)
	if !ok {
		return LoginFlow{}, notInstalled(agentID)
	}
	started := false
	defer func() {
		if !started {
			release()
		}
	}()
	s.mu.Lock()
	methods := s.st(agentID).methods
	s.mu.Unlock()
	if methods == nil {
		// Learn the auth methods with a quick initialize.
		ictx, cancel := context.WithTimeout(ctx, 90*time.Second)
		a, err := acp.Start(ictx, acp.Command{Path: in.Command, Args: in.Args, Env: s.agentEnv(in, s.cfg.AgentHome), Dir: s.agentDir(agentID)}, acp.StartOptions{ClientVer: s.cfg.ClientVersion})
		cancel()
		if err == nil {
			methods = a.Init.AuthMethods
			a.Close()
			s.mu.Lock()
			s.st(agentID).methods = methods
			s.mu.Unlock()
		}
	}
	spec, err := s.loginSpec(agentID, in, methodID, methods)
	if err != nil {
		return LoginFlow{}, err
	}
	if spec.Dir == "" {
		spec.Dir = s.cfg.AgentHome
	}
	if spec.Check == nil {
		spec.Check = profiles[agentID].credChanged(s.cfg.AgentHome)
	}

	// One flow per agent.
	s.mu.Lock()
	if old := s.byAgent[agentID]; old != "" {
		if p := s.logins[old]; p != nil && !p.snapshot().Done() {
			s.mu.Unlock()
			p.finish(LoginCancelled, "Replaced by a new sign-in.")
			s.mu.Lock()
		}
	}
	s.mu.Unlock()

	id := newID()
	p, err := startLogin(id, agentID, *spec, s.cfg.OnLoginUpdated, func(f LoginFlow) {
		release()
		s.afterLogin(agentID, f)
	})
	if err != nil {
		return LoginFlow{}, &Error{Code: "login_failed", Message: "Could not start the sign-in.", Hint: err.Error()}
	}
	started = true
	s.mu.Lock()
	s.logins[id] = p
	s.byAgent[agentID] = id
	// Forget finished flows older than an hour.
	for k, lp := range s.logins {
		f := lp.snapshot()
		if f.Done() && time.Since(f.StartedAt) > time.Hour {
			delete(s.logins, k)
		}
	}
	s.mu.Unlock()
	return p.snapshot(), nil
}

func (s *Service) loginSpec(agentID string, in *Install, methodID string, methods []acp.AuthMethod) (*LoginSpec, error) {
	prof := profiles[agentID]
	home := s.cfg.AgentHome
	terminalSpec := func(m acp.AuthMethod) *LoginSpec {
		cmd, args, env := m.TerminalCommand()
		spec := &LoginSpec{Command: in.Command, Args: append(append([]string(nil), in.Args...), args...)}
		if cmd != "" {
			spec.Command, spec.Args = cmd, args
		}
		spec.Env = s.agentEnv(in, home, env)
		return spec
	}
	finish := func(spec *LoginSpec) *LoginSpec {
		spec.Env = append(s.agentEnv(in, home), spec.Env...)
		return spec
	}
	if methodID != "" {
		for _, m := range methods {
			if m.ID != methodID {
				continue
			}
			if m.IsTerminal() {
				return terminalSpec(m), nil
			}
			if prof.Login != nil {
				if spec := prof.Login(in, home); spec != nil {
					return finish(spec), nil
				}
			}
			return nil, &Error{Code: "login_unsupported", Message: "The sign-in method “" + m.Name + "” cannot run on the server.", Hint: "Pick another method, or set the agent's API key in the server environment.", Status: 400}
		}
		return nil, &Error{Code: "login_method_not_found", Message: "This agent has no sign-in method " + methodID + ".", Status: 400}
	}
	if prof.Login != nil {
		if spec := prof.Login(in, home); spec != nil {
			return finish(spec), nil
		}
	}
	var terms []acp.AuthMethod
	for _, m := range methods {
		if m.IsTerminal() {
			terms = append(terms, m)
		}
	}
	if len(terms) > 0 {
		best := terms[0]
		for _, pref := range prof.PreferArgs {
			for _, m := range terms {
				_, args, _ := m.TerminalCommand()
				if strings.Contains(strings.Join(args, " "), pref) {
					best = m
					goto found
				}
			}
		}
	found:
		return terminalSpec(best), nil
	}
	return nil, &Error{Code: "login_unsupported", Message: "This agent has no sign-in that can run on the server.", Hint: "Sign in on the server with the agent's own CLI, or give it an API key in the server environment.", Status: 400}
}

func (s *Service) afterLogin(agentID string, f LoginFlow) {
	if f.State == LoginSucceeded {
		s.mu.Lock()
		st := s.st(agentID)
		st.auth = "ok"
		st.lastError = ""
		s.mu.Unlock()
		s.notify(agentID)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), s.cfg.ProbeTimeout)
			defer cancel()
			_, _ = s.Probe(ctx, agentID)
		}()
	}
}

func (s *Service) loginProc(id string) (*loginProc, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.logins[id]
	if p == nil {
		return nil, &Error{Code: "login_not_found", Message: "This sign-in does not exist or has expired.", Status: 404}
	}
	return p, nil
}

// Login returns a login flow.
func (s *Service) Login(id string) (LoginFlow, error) {
	p, err := s.loginProc(id)
	if err != nil {
		return LoginFlow{}, err
	}
	return p.snapshot(), nil
}

// LoginInput writes a line (e.g. a pasted code) to the flow's terminal.
func (s *Service) LoginInput(id, text string) (LoginFlow, error) {
	p, err := s.loginProc(id)
	if err != nil {
		return LoginFlow{}, err
	}
	if err := p.input(text); err != nil {
		return p.snapshot(), err
	}
	return p.snapshot(), nil
}

// CancelLogin stops a flow.
func (s *Service) CancelLogin(id string) (LoginFlow, error) {
	p, err := s.loginProc(id)
	if err != nil {
		return LoginFlow{}, err
	}
	p.finish(LoginCancelled, "Sign-in cancelled.")
	<-p.exited
	return p.snapshot(), nil
}

// Logout signs the agent out (in the agent home, so every bot).
func (s *Service) Logout(ctx context.Context, agentID string) error {
	if _, ok := s.find(ctx, agentID); !ok {
		return notFound(agentID)
	}
	in, ok := s.readInstall(agentID)
	if !ok {
		return notInstalled(agentID)
	}
	prof := profiles[agentID]
	var err error
	switch {
	case agentID == "gemini":
		for _, f := range []string{"oauth_creds.json", "google_accounts.json"} {
			if e := os.Remove(filepath.Join(s.cfg.AgentHome, ".gemini", f)); e != nil && !os.IsNotExist(e) {
				err = e
			}
		}
	case prof.Logout != nil && prof.Logout(in, s.cfg.AgentHome) != nil:
		spec := prof.Logout(in, s.cfg.AgentHome)
		err = runLogged(ctx, nil, s.agentEnv(in, s.cfg.AgentHome), s.cfg.AgentHome, spec.Command, spec.Args...)
	default:
		err = s.acpLogout(ctx, agentID, in)
	}
	if err != nil {
		return &Error{Code: "logout_failed", Message: "Could not sign out.", Hint: err.Error()}
	}
	s.mu.Lock()
	st := s.st(agentID)
	st.auth = "required"
	st.models = nil
	s.mu.Unlock()
	_ = os.Remove(filepath.Join(s.agentDir(agentID), "models.json"))
	s.notify(agentID)
	return nil
}

func (s *Service) acpLogout(ctx context.Context, agentID string, in *Install) error {
	ictx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	a, err := acp.Start(ictx, acp.Command{Path: in.Command, Args: in.Args, Env: s.agentEnv(in, s.cfg.AgentHome), Dir: s.agentDir(agentID)}, acp.StartOptions{ClientVer: s.cfg.ClientVersion})
	if err != nil {
		return err
	}
	defer a.Close()
	if a.Init.AgentCapabilities.Auth.Logout == nil {
		return fmt.Errorf("this agent cannot sign out from Acorn; sign out with its own CLI on the server")
	}
	return a.Call(ictx, "logout", map[string]any{}, nil)
}

// Close cancels running login flows.
func (s *Service) Close() {
	s.mu.Lock()
	var ps []*loginProc
	for _, p := range s.logins {
		ps = append(ps, p)
	}
	s.mu.Unlock()
	for _, p := range ps {
		p.finish(LoginCancelled, "Server is stopping.")
	}
}

// CheckInstalled probes, one after another, every installed agent whose
// sign-in has not been checked since the server started. The sign-in state
// lives in memory only, so without this an agent with no known credential
// file (Antigravity) stays "Installed" and out of the model picker after a
// restart, even when bots use it.
func (s *Service) CheckInstalled(ctx context.Context) {
	for _, id := range s.Installed() {
		s.mu.Lock()
		checked := !s.st(id).authCheckedAt.IsZero()
		s.mu.Unlock()
		if checked {
			continue
		}
		pctx, cancel := context.WithTimeout(ctx, s.cfg.ProbeTimeout)
		_, _ = s.Probe(pctx, id)
		cancel()
		if ctx.Err() != nil {
			return
		}
	}
}

// markSignedIn records that the agent just opened a session, which proves
// its sign-in works.
func (s *Service) markSignedIn(id string) {
	s.mu.Lock()
	st := s.st(id)
	changed := st.auth != "ok"
	st.auth = "ok"
	st.authCheckedAt = time.Now()
	s.mu.Unlock()
	if changed {
		s.notify(id)
	}
}

// Installed lists installed agent ids.
func (s *Service) Installed() []string {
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
