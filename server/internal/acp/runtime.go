package acp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"acorn/internal/runtime"
)

// Options configure an ACP runtime for one agent.
type Options struct {
	AgentID string
	// Command starts the agent. Command.Env is the base environment (see
	// BuildEnv); SessionConfig.Env is laid over it. Command.Dir is replaced
	// by SessionConfig.WorkDir.
	Command       Command
	ClientVersion string
	// DefaultMode is the session mode set after a session starts when the
	// brain sets no "mode" option (e.g. "default" for Claude, so every
	// sensitive tool call goes to Acorn's approvals). Empty keeps the
	// agent's own default.
	DefaultMode string
	// HookList is the method that lists the hooks of an agent, and
	// HookCommand the one that must be among them and trusted, because it
	// brings the agent's tool calls to Acorn's approvals. Without it, and in
	// a session without tools, the agent runs in SafeMode whatever the brain
	// says.
	HookList, HookCommand, SafeMode string
	// MetaSystemPrompt sends the prompt as _meta.systemPrompt {append} when
	// the agent does not advertise sessionCapabilities.systemPrompt (older
	// claude-agent-acp versions).
	MetaSystemPrompt bool
	// SessionMeta is merged into _meta of session/new and session/load
	// (agent-specific session options).
	SessionMeta Meta
	// BareMeta is SessionMeta for a session without tools.
	BareMeta Meta
	// AuthMethodID, when set, is passed to authenticate before session/new.
	AuthMethodID string
	// StdioBridge turns an HTTP MCP server into a stdio one for agents
	// without HTTP MCP support. Nil uses DefaultStdioBridge.
	StdioBridge func(runtime.MCPServer) (runtime.MCPServer, bool)
	// ExtraRoots are folders besides the work dir the agent may read/write.
	ExtraRoots []string
	// SessionTimeout bounds session/new and session/load (default 3 min).
	SessionTimeout time.Duration
	// CancelGrace is how long Prompt waits for the agent to end a cancelled
	// turn before giving up on it (default 15s).
	CancelGrace time.Duration
	// Trace receives raw protocol lines (debugging).
	Trace func(dir string, line []byte)
}

// AuthRequiredError means the agent needs a sign-in before it can run.
type AuthRequiredError struct {
	AgentID string
	Methods []AuthMethod
	Err     error
}

func (e *AuthRequiredError) Error() string {
	return fmt.Sprintf("agent %s needs sign-in: %v", e.AgentID, e.Err)
}

func (e *AuthRequiredError) Unwrap() error { return e.Err }

// DefaultStdioBridge runs "<acorn binary> mcp-bridge --url URL [--header
// 'Name: value']..." so agents without HTTP MCP support reach HTTP servers.
func DefaultStdioBridge(s runtime.MCPServer) (runtime.MCPServer, bool) {
	exe, err := os.Executable()
	if err != nil {
		return s, false
	}
	args := []string{"mcp-bridge", "--url", s.URL}
	keys := make([]string, 0, len(s.Headers))
	for k := range s.Headers {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		args = append(args, "--header", k+": "+s.Headers[k])
	}
	return runtime.MCPServer{Name: s.Name, Command: exe, Args: args, Env: s.Env}, true
}

// Runtime runs one bot session on an ACP agent. It implements
// runtime.Runtime.
type Runtime struct {
	opts  Options
	brain runtime.Brain

	agent     *Agent
	sessionID string
	authState string
	host      runtime.Host
	cfg       runtime.SessionConfig
	fs        FSPolicy
	terms     *Terminals

	mu       sync.Mutex
	config   []ConfigOption
	modes    *SessionModeState
	models   *SessionModelState
	commands []AvailableCommand
	tools    map[string]*runtime.ToolCall
	started  map[string]time.Time // when a call was first heard of or allowed
	termOf   map[string]string    // tool call -> its terminal
	children map[string]*child    // the agent's own subagents, by session id
	turn     *turnState
	costBase float64 // the session's cost total at the end of the last turn
	suppress bool    // drop updates (session/load history replay)
	// The last compaction the agent reported, and its summary as streamed.
	compaction     CompactionUpdate
	compactSummary strings.Builder
	closed         bool
}

type turnState struct {
	hidden     bool
	text       strings.Builder
	permCtx    context.Context
	permCancel context.CancelFunc
	usage      *runtime.Usage
	// cost is the last running total of the session's cost the agent
	// reported in this turn (haveCost); model is the model it named.
	cost     float64
	haveCost bool
	model    string
}

// New makes a runtime. Open starts the agent.
func New(b runtime.Brain, opts Options) *Runtime {
	if opts.SessionTimeout == 0 {
		opts.SessionTimeout = 3 * time.Minute
	}
	if opts.CancelGrace == 0 {
		opts.CancelGrace = 15 * time.Second
	}
	if opts.StdioBridge == nil {
		opts.StdioBridge = DefaultStdioBridge
	}
	return &Runtime{opts: opts, brain: b, tools: map[string]*runtime.ToolCall{},
		started: map[string]time.Time{}, termOf: map[string]string{}, children: map[string]*child{}}
}

var _ runtime.Runtime = (*Runtime)(nil)

// SessionID returns the ACP session id.
func (r *Runtime) SessionID() string { return r.sessionID }

// AuthState is the agent's answer to auth/status ("authenticated",
// "unauthenticated", "not_required", "unknown"), or "" when it was not asked.
func (r *Runtime) AuthState() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.authState
}

// AgentInfo returns the agent's initialize response.
func (r *Runtime) AgentInfo() InitializeResponse {
	if r.agent == nil {
		return InitializeResponse{}
	}
	return r.agent.Init
}

// Open implements runtime.Runtime.
func (r *Runtime) Open(ctx context.Context, cfg runtime.SessionConfig, host runtime.Host) (string, bool, error) {
	r.cfg, r.host = cfg, host
	if cfg.WorkDir != "" {
		if err := os.MkdirAll(cfg.WorkDir, 0o755); err != nil {
			return "", false, err
		}
		if err := WriteInstructionFiles(cfg.WorkDir, cfg.SystemPrompt); err != nil {
			return "", false, fmt.Errorf("write instruction files: %w", err)
		}
	}
	cmd := r.opts.Command
	cmd.Env = BuildEnv(cmd.Env, cfg.Env)
	cmd.Dir = cfg.WorkDir
	r.fs = NewFSPolicy(cfg.WorkDir, r.opts.ExtraRoots...).WithReadOnly(cfg.ReadOnlyDirs...)
	r.terms = &Terminals{Dir: cfg.WorkDir, Env: cmd.Env, Wrap: cfg.Wrap}
	cmd.Path, cmd.Args = cfg.Wrap.Apply(cmd.Path, cmd.Args)

	a, err := Start(ctx, cmd, StartOptions{ClientVer: r.opts.ClientVersion, Trace: r.opts.Trace})
	if err != nil {
		return "", false, err
	}
	r.agent = a
	a.SetPending(r)

	if r.opts.AuthMethodID != "" {
		actx, cancel := context.WithTimeout(ctx, r.opts.SessionTimeout)
		err := a.Call(actx, "authenticate", AuthenticateRequest{MethodID: r.opts.AuthMethodID}, nil)
		cancel()
		if err != nil {
			a.Close()
			return "", false, &AuthRequiredError{AgentID: r.opts.AgentID, Methods: a.Init.AuthMethods, Err: err}
		}
	} else if st := a.Init.AgentCapabilities.Auth.Status; len(st) > 0 && string(st) != "null" {
		// Some agents (claude-agent-acp) create sessions without credentials
		// and fail only at the first prompt. auth/status tells us earlier.
		sctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		var resp AuthStatusResponse
		err := a.Call(sctx, "auth/status", struct{}{}, &resp)
		cancel()
		if err == nil {
			r.mu.Lock()
			r.authState = resp.State
			r.mu.Unlock()
			if resp.State == "unauthenticated" {
				a.Close()
				return "", false, &AuthRequiredError{AgentID: r.opts.AgentID, Methods: a.Init.AuthMethods, Err: errors.New("the agent reports that nobody is signed in")}
			}
		}
	}

	servers := r.mcpServers(cfg.MCPServers)
	sp, meta := r.systemPrompt(cfg.SystemPrompt)
	own := r.opts.SessionMeta
	if (cfg.Bare || cfg.Lean) && r.opts.BareMeta != nil {
		own = r.opts.BareMeta
	}
	if (cfg.Bare || cfg.Lean) && sp != nil && canOverride(r.agent.Init.AgentCapabilities.SessionCapabilities.SystemPrompt) {
		sp.Mode = "override"
	}
	if len(own) > 0 {
		merged := Meta{}
		for k, v := range own {
			merged[k] = v
		}
		for k, v := range meta {
			merged[k] = v
		}
		meta = merged
	}

	resumed := false
	if cfg.ResumeID != "" && a.Init.AgentCapabilities.LoadSession {
		r.mu.Lock()
		r.suppress = true
		r.mu.Unlock()
		lctx, cancel := context.WithTimeout(ctx, r.opts.SessionTimeout)
		var resp LoadSessionResponse
		err := a.Call(lctx, "session/load", LoadSessionRequest{SessionID: cfg.ResumeID, Cwd: cfg.WorkDir, MCPServers: servers, SystemPrompt: sp, Meta: meta}, &resp)
		cancel()
		r.mu.Lock()
		r.suppress = false
		r.mu.Unlock()
		if err == nil {
			r.sessionID, resumed = cfg.ResumeID, true
			r.mu.Lock()
			r.costBase = cfg.CostSoFar // the agent goes on counting from here
			r.mu.Unlock()
			r.setState(resp.ConfigOptions, resp.Modes, resp.Models)
		} else if IsAuthRequired(err) {
			a.Close()
			return "", false, &AuthRequiredError{AgentID: r.opts.AgentID, Methods: a.Init.AuthMethods, Err: err}
		} else if !a.Alive() {
			return "", false, err
		}
	}
	if !resumed {
		nctx, cancel := context.WithTimeout(ctx, r.opts.SessionTimeout)
		var resp NewSessionResponse
		err := a.Call(nctx, "session/new", NewSessionRequest{Cwd: cfg.WorkDir, MCPServers: servers, SystemPrompt: sp, Meta: meta}, &resp)
		cancel()
		if err != nil {
			a.Close()
			if IsAuthRequired(err) {
				return "", false, &AuthRequiredError{AgentID: r.opts.AgentID, Methods: a.Init.AuthMethods, Err: err}
			}
			return "", false, fmt.Errorf("session/new: %w", err)
		}
		r.sessionID = resp.SessionID
		r.setState(resp.ConfigOptions, resp.Modes, resp.Models)
	}
	a.Register(r.sessionID, r)
	a.SetPending(nil)

	// Apply the brain: model, options, then the default mode.
	opts := map[string]string{}
	for k, v := range r.brain.Options {
		opts[k] = v
	}
	if _, ok := opts["mode"]; !ok && r.opts.DefaultMode != "" && r.hasMode(r.opts.DefaultMode) {
		opts["mode"] = r.opts.DefaultMode
	}
	if r.opts.SafeMode != "" && r.hasMode(r.opts.SafeMode) {
		if cfg.Bare {
			opts["mode"] = r.opts.SafeMode
		} else if !r.hooked(ctx) {
			opts["mode"] = r.opts.SafeMode
			r.emit(runtime.Notice{Level: "warning", Text: "Acorn could not connect its approvals to this agent, so it may only read. Update the agent under Settings › Brains."})
		}
	}
	if r.brain.Model != "" || len(opts) > 0 {
		if err := r.SetModel(ctx, r.brain.Model, opts); err != nil {
			r.emit(runtime.Notice{Level: "warning", Text: "Could not apply brain settings: " + err.Error()})
		}
	}
	return r.sessionID, resumed, nil
}

// hooked reports whether the agent will ask Acorn before each tool.
func (r *Runtime) hooked(ctx context.Context) bool {
	if r.opts.HookCommand == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	h, err := FindHook(ctx, r.agent, r.opts.HookList, r.cfg.WorkDir, r.opts.HookCommand)
	return err == nil && h.Trust == "trusted"
}

// canOverride reads whether an agent lets the client replace its prompt.
func canOverride(capability any) bool {
	b, _ := json.Marshal(capability)
	var c struct {
		Mode map[string]any `json:"mode"`
	}
	_ = json.Unmarshal(b, &c)
	_, ok := c.Mode["override"]
	return ok
}

func (r *Runtime) systemPrompt(prompt string) (*SystemPrompt, Meta) {
	prompt = strings.TrimSpace(prompt)
	if prompt == "" {
		return nil, nil
	}
	if r.agent.Init.AgentCapabilities.SessionCapabilities.SystemPrompt != nil {
		return &SystemPrompt{Mode: "append", Content: []ContentBlock{{Type: "text", Text: prompt}}}, nil
	}
	if r.opts.MetaSystemPrompt {
		return nil, Meta{"systemPrompt": map[string]any{"append": prompt}}
	}
	return nil, nil // AGENTS.md / CLAUDE.md carry it
}

func (r *Runtime) mcpServers(in []runtime.MCPServer) []MCPServer {
	caps := r.agent.Init.AgentCapabilities.MCPCapabilities
	out := []MCPServer{}
	for _, s := range in {
		if s.URL != "" && !caps.HTTP {
			bs, ok := r.opts.StdioBridge(s)
			if !ok {
				r.emit(runtime.Notice{Level: "warning", Text: fmt.Sprintf("MCP server %q skipped: the agent does not support HTTP MCP servers", s.Name)})
				continue
			}
			s = bs
		}
		if s.URL != "" {
			w := MCPServer{Type: "http", Name: s.Name, URL: s.URL}
			keys := make([]string, 0, len(s.Headers))
			for k := range s.Headers {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				w.Headers = append(w.Headers, HTTPHeader{Name: k, Value: s.Headers[k]})
			}
			out = append(out, w)
			continue
		}
		w := MCPServer{Name: s.Name, Command: s.Command, Args: s.Args}
		keys := make([]string, 0, len(s.Env))
		for k := range s.Env {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			w.Env = append(w.Env, EnvVariable{Name: k, Value: s.Env[k]})
		}
		out = append(out, w)
	}
	return out
}

func (r *Runtime) setState(cfg []ConfigOption, modes *SessionModeState, models *SessionModelState) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if cfg != nil {
		r.config = cfg
	}
	if modes != nil {
		r.modes = modes
	}
	if models != nil {
		r.models = models
	}
}

func (r *Runtime) hasMode(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.modes != nil {
		for _, m := range r.modes.AvailableModes {
			if m.ID == id {
				return true
			}
		}
	}
	for _, o := range r.config {
		if o.Category == "mode" || o.ID == "mode" {
			for _, v := range o.Options {
				if v.Value == id {
					return true
				}
			}
		}
	}
	return false
}

// ConfigOptions returns the session's current config options.
func (r *Runtime) ConfigOptions() []ConfigOption {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]ConfigOption(nil), r.config...)
}

// Models lists the models the session offers.
func (r *Runtime) Models() []ModelInfo {
	r.mu.Lock()
	defer r.mu.Unlock()
	return ModelsFrom(r.config, r.models)
}

// CurrentModel returns the current model value ("" if unknown).
func (r *Runtime) CurrentModel() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if o := findOption(r.config, "model"); o != nil {
		return o.Current()
	}
	if r.models != nil {
		return r.models.CurrentModelID
	}
	return ""
}

func (r *Runtime) emit(e runtime.Event) {
	if r.host == nil {
		return
	}
	r.host.Emit(e)
}

// Prompt implements runtime.Runtime.
func (r *Runtime) Prompt(ctx context.Context, req runtime.PromptRequest) (runtime.TurnResult, error) {
	return r.prompt(ctx, req, false)
}

func (r *Runtime) prompt(ctx context.Context, req runtime.PromptRequest, hidden bool) (runtime.TurnResult, error) {
	if r.agent == nil || r.sessionID == "" {
		return runtime.TurnResult{}, errNoSession
	}
	r.mu.Lock()
	if r.turn != nil {
		r.mu.Unlock()
		return runtime.TurnResult{}, errors.New("acp: a turn is already running")
	}
	pctx, pcancel := context.WithCancel(context.Background())
	t := &turnState{hidden: hidden, permCtx: pctx, permCancel: pcancel}
	r.turn = t
	r.mu.Unlock()
	defer func() {
		pcancel()
		r.mu.Lock()
		r.turn = nil
		r.mu.Unlock()
	}()

	blocks := r.contentBlocks(req)

	// The call runs on its own context so a cancelled turn still gets its
	// stopReason; ctx cancellation sends session/cancel.
	callCtx, callCancel := context.WithCancel(context.Background())
	defer callCancel()
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		select {
		case <-ctx.Done():
			_ = r.Cancel(context.Background())
			select {
			case <-time.After(r.opts.CancelGrace):
				callCancel()
			case <-stop:
			}
		case <-stop:
		}
	}()

	var resp PromptResponse
	err := r.agent.Call(callCtx, "session/prompt", PromptRequest{SessionID: r.sessionID, Prompt: blocks}, &resp)
	res := runtime.TurnResult{FinalText: strings.TrimSpace(t.text.String())}
	if err != nil {
		if ctx.Err() != nil {
			res.StopReason = runtime.StopCancelled
			return res, nil
		}
		if IsAuthRequired(err) {
			return res, &AuthRequiredError{AgentID: r.opts.AgentID, Methods: r.agent.Init.AuthMethods, Err: err}
		}
		return res, err
	}
	res.StopReason = resp.StopReason
	if res.StopReason == "" {
		res.StopReason = runtime.StopEndTurn
	}
	if ctx.Err() != nil {
		res.StopReason = runtime.StopCancelled
	}
	if u := r.turnUsage(t, resp.Usage); u != nil {
		if hidden {
			u.Source = "summary"
		}
		r.emit(*u)
	}
	return res, nil
}

func (r *Runtime) contentBlocks(req runtime.PromptRequest) []ContentBlock {
	caps := r.agent.Init.AgentCapabilities.PromptCapabilities
	var out []ContentBlock
	prefix := HandoffText(req.Handoff)
	for _, c := range req.Content {
		switch c.Type {
		case "image":
			if caps.Image {
				out = append(out, ContentBlock{Type: "image", Data: c.Data, MimeType: c.MimeType, URI: c.URI})
			} else {
				out = append(out, ContentBlock{Type: "text", Text: fmt.Sprintf("[Image attached: %s (this agent cannot view images)]", firstNonEmpty(c.Name, c.URI, c.MimeType))})
			}
		case "resource_link":
			out = append(out, ContentBlock{Type: "resource_link", URI: c.URI, Name: firstNonEmpty(c.Name, c.URI), MimeType: c.MimeType})
		default:
			out = append(out, ContentBlock{Type: "text", Text: c.Text})
		}
	}
	if prefix != "" {
		if len(out) > 0 && out[0].Type == "text" {
			out[0].Text = prefix + out[0].Text
		} else {
			out = append([]ContentBlock{{Type: "text", Text: prefix}}, out...)
		}
	}
	if len(out) == 0 {
		out = []ContentBlock{{Type: "text", Text: ""}}
	}
	return out
}

func firstNonEmpty(ss ...string) string {
	for _, s := range ss {
		if s != "" {
			return s
		}
	}
	return ""
}

// CanSteer implements runtime.Steerer: true when the agent advertised the
// steering extension at initialize.
func (r *Runtime) CanSteer() bool {
	return r.agent != nil && r.agent.Init.SupportsSteering()
}

// Steer implements runtime.Steerer with _session/steering. The agent takes
// the message in at its next tool boundary; the running session/prompt then
// ends only after the agent answered it.
func (r *Runtime) Steer(ctx context.Context, content []runtime.ContentBlock) error {
	if !r.CanSteer() {
		return runtime.ErrUnsupported
	}
	if r.sessionID == "" {
		return errNoSession
	}
	r.mu.Lock()
	t := r.turn
	r.mu.Unlock()
	if t == nil || t.hidden {
		return runtime.ErrNoTurn
	}
	var resp SteerResponse
	err := r.agent.Call(ctx, SteerMethod, SteerRequest{SessionID: r.sessionID, Prompt: r.contentBlocks(runtime.PromptRequest{Content: content}),
		Meta: Meta{"steering": map[string]any{"idleBehavior": "promptRequired"}}}, &resp)
	if err != nil {
		return err
	}
	switch resp.Outcome {
	case "injected":
		return nil
	case "promptRequired":
		return runtime.ErrNoTurn
	case "startedNewTurn":
		// An agent that ignored idleBehavior runs it as a turn of its own,
		// which Acorn does not follow. Should not happen with the agents above.
		return fmt.Errorf("acp: the agent started a new turn for the message")
	}
	return fmt.Errorf("acp: the agent could not take the message (%s)", firstNonEmpty(resp.Outcome, "no answer"))
}

// Cancel implements runtime.Runtime: session/cancel, and every pending
// permission request is answered "cancelled".
func (r *Runtime) Cancel(ctx context.Context) error {
	if r.agent == nil || r.sessionID == "" {
		return nil
	}
	r.mu.Lock()
	t := r.turn
	r.mu.Unlock()
	if t == nil {
		return nil
	}
	err := r.agent.Notify("session/cancel", CancelNotification{SessionID: r.sessionID})
	t.permCancel()
	return err
}

// SetModel implements runtime.Runtime. model is matched against the agent's
// model option (value, name, or fuzzy); options are matched by config option
// id or category ("effort" → thought_level, "mode", "speed"/"fast").
func (r *Runtime) SetModel(ctx context.Context, model string, options map[string]string) error {
	if r.agent == nil || r.sessionID == "" {
		return errNoSession
	}
	var errs []string
	if model != "" {
		if err := r.setModel(ctx, model); err != nil {
			if errors.Is(err, runtime.ErrUnsupported) {
				return err
			}
			errs = append(errs, err.Error())
		} else {
			r.brain.Model = model
		}
	}
	keys := make([]string, 0, len(options))
	for k := range options {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	// Apply mode last: some agents reset modes on model change.
	sort.SliceStable(keys, func(i, j int) bool { return keys[j] == "mode" && keys[i] != "mode" })
	for _, k := range keys {
		if err := r.setOption(ctx, k, options[k]); err != nil {
			errs = append(errs, err.Error())
		}
	}
	if len(errs) > 0 {
		return errors.New(strings.Join(errs, "; "))
	}
	return nil
}

func (r *Runtime) setModel(ctx context.Context, model string) error {
	r.mu.Lock()
	opt := findOption(r.config, "model")
	models := r.models
	r.mu.Unlock()
	if opt != nil {
		v, ok := matchValue(model, opt.Options)
		if !ok {
			return fmt.Errorf("model %q is not offered by this agent (available: %s)", model, valueList(opt.Options))
		}
		if v == opt.Current() {
			return nil
		}
		return r.setConfig(ctx, *opt, v)
	}
	if models != nil {
		var opts []ConfigSelectOption
		for _, m := range models.AvailableModels {
			opts = append(opts, ConfigSelectOption{Value: m.ModelID, Name: m.Name})
		}
		v, ok := matchValue(model, opts)
		if !ok {
			return fmt.Errorf("model %q is not offered by this agent (available: %s)", model, valueList(opts))
		}
		if v == models.CurrentModelID {
			return nil
		}
		cctx, cancel := context.WithTimeout(ctx, time.Minute)
		defer cancel()
		if err := r.agent.Call(cctx, "session/set_model", SetModelRequest{SessionID: r.sessionID, ModelID: v}, nil); err != nil {
			if IsMethodNotFound(err) {
				return runtime.ErrUnsupported
			}
			return err
		}
		r.mu.Lock()
		r.models.CurrentModelID = v
		r.mu.Unlock()
		return nil
	}
	return runtime.ErrUnsupported
}

var optionAliases = map[string][]string{
	"effort":    {"thought_level"},
	"thinking":  {"thought_level"},
	"reasoning": {"thought_level"},
	"fast":      {"speed"},
	"speed":     {"speed"},
	"mode":      {"mode"},
	"model":     {"model"},
}

// findOption finds a config option by id, then by category alias.
func findOption(cfg []ConfigOption, key string) *ConfigOption {
	for i := range cfg {
		if cfg[i].ID == key {
			return &cfg[i]
		}
	}
	cats := append([]string{key}, optionAliases[key]...)
	for _, c := range cats {
		for i := range cfg {
			if cfg[i].Category == c {
				return &cfg[i]
			}
		}
	}
	return nil
}

func valueList(opts []ConfigSelectOption) string {
	var vs []string
	for _, o := range opts {
		vs = append(vs, o.Value)
	}
	return strings.Join(vs, ", ")
}

func (r *Runtime) setOption(ctx context.Context, key, val string) error {
	r.mu.Lock()
	opt := findOption(r.config, key)
	modes := r.modes
	r.mu.Unlock()
	if opt != nil {
		if opt.Type == "boolean" {
			b := val == "true" || val == "on" || val == "1" || val == "yes"
			if opt.Current() == fmt.Sprint(b) {
				return nil
			}
			return r.setConfigBool(ctx, *opt, b)
		}
		v, ok := matchValue(val, opt.Options)
		if !ok {
			return fmt.Errorf("%s %q is not offered (available: %s)", opt.Name, val, valueList(opt.Options))
		}
		if v == opt.Current() {
			return nil
		}
		return r.setConfig(ctx, *opt, v)
	}
	if key == "mode" && modes != nil {
		var opts []ConfigSelectOption
		for _, m := range modes.AvailableModes {
			opts = append(opts, ConfigSelectOption{Value: m.ID, Name: m.Name})
		}
		v, ok := matchValue(val, opts)
		if !ok {
			return fmt.Errorf("mode %q is not offered (available: %s)", val, valueList(opts))
		}
		cctx, cancel := context.WithTimeout(ctx, time.Minute)
		defer cancel()
		if err := r.agent.Call(cctx, "session/set_mode", SetModeRequest{SessionID: r.sessionID, ModeID: v}, nil); err != nil {
			return err
		}
		r.mu.Lock()
		r.modes.CurrentModeID = v
		r.mu.Unlock()
		return nil
	}
	return fmt.Errorf("option %q is not offered by this agent", key)
}

func (r *Runtime) setConfig(ctx context.Context, opt ConfigOption, value string) error {
	return r.callSetConfig(ctx, SetConfigOptionRequest{SessionID: r.sessionID, ConfigID: opt.ID, Value: value})
}

func (r *Runtime) setConfigBool(ctx context.Context, opt ConfigOption, value bool) error {
	return r.callSetConfig(ctx, SetConfigOptionRequest{SessionID: r.sessionID, ConfigID: opt.ID, Type: "boolean", Value: value})
}

func (r *Runtime) callSetConfig(ctx context.Context, req SetConfigOptionRequest) error {
	cctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	var resp SetConfigOptionResponse
	if err := r.agent.Call(cctx, "session/set_config_option", req, &resp); err != nil {
		return fmt.Errorf("set %s: %w", req.ConfigID, err)
	}
	r.mu.Lock()
	if len(resp.ConfigOptions) > 0 {
		r.config = resp.ConfigOptions
	} else {
		for i := range r.config {
			if r.config[i].ID == req.ConfigID {
				b, _ := json.Marshal(req.Value)
				r.config[i].CurrentValue = b
			}
		}
	}
	r.mu.Unlock()
	return nil
}

// SummaryInstructions is the default handoff summary request.
const SummaryInstructions = "Write a handoff summary of this whole conversation for another assistant who will continue it. Include: who the user is and what they want, decisions made, facts learned, open tasks and next steps, files and resources touched, and any commitments. Be complete but compact. Reply with the summary only."

// turnUsage is the usage of a finished turn: tokens from the prompt
// response, the context size and cost from usage_update. A cost the agent
// reports is a running total for the session; the turn's part is what it
// added since the last turn.
func (r *Runtime) turnUsage(t *turnState, pu *PromptUsage) *runtime.Usage {
	r.mu.Lock()
	defer r.mu.Unlock()
	var u runtime.Usage
	have := false
	if t.usage != nil {
		u, have = *t.usage, true
	}
	if pu != nil {
		have = true
		in := pu.InputTokens
		cache := pu.CachedReadTokens + pu.CachedWriteTokens
		// Claude's agent counts input without the cache (Anthropic's way);
		// others (Codex) count it in. runtime.Usage wants it in.
		if strings.HasPrefix(r.opts.AgentID, "claude") || cache > in {
			in += cache
		}
		u.InputTokens, u.OutputTokens = in, pu.OutputTokens
		u.CacheReadTokens, u.CacheWriteTokens = pu.CachedReadTokens, pu.CachedWriteTokens
	}
	if t.haveCost {
		have = true
		d := t.cost - r.costBase
		if d < 0 { // the agent started counting again
			d = t.cost
		}
		r.costBase = t.cost
		u.CostUSD, u.CostKnown, u.CostSource, u.SessionCostUSD = d, true, "agent", t.cost
	}
	if t.model != "" {
		u.Model = t.model
	}
	if !have {
		return nil
	}
	return &u
}

// Summarize implements runtime.Runtime: a hidden prompt whose updates are
// not emitted. Permission requests during it are refused.
func (r *Runtime) Summarize(ctx context.Context, instructions string) (string, error) {
	if instructions == "" {
		instructions = SummaryInstructions
	}
	res, err := r.prompt(ctx, runtime.PromptRequest{Content: []runtime.ContentBlock{{Type: "text", Text: instructions}}}, true)
	if err != nil {
		return "", err
	}
	if res.StopReason == runtime.StopCancelled {
		return "", context.Canceled
	}
	if strings.TrimSpace(res.FinalText) == "" {
		return "", errors.New("agent returned an empty summary")
	}
	return res.FinalText, nil
}

// Close implements runtime.Runtime.
func (r *Runtime) Close() error {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return nil
	}
	r.closed = true
	t := r.turn
	r.mu.Unlock()
	if t != nil {
		t.permCancel()
	}
	if r.agent == nil {
		return nil
	}
	if r.sessionID != "" && r.agent.Alive() && r.agent.Init.AgentCapabilities.SessionCapabilities.Close != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = r.agent.Call(ctx, "session/close", map[string]string{"sessionId": r.sessionID}, nil)
		cancel()
	}
	r.agent.Unregister(r.sessionID)
	if r.terms != nil {
		r.terms.CloseAll()
	}
	return r.agent.Close()
}

// Session handler side.

// FS implements SessionHandler.
func (r *Runtime) FS() *FSPolicy { return &r.fs }

// Terminals implements SessionHandler.
func (r *Runtime) Terminals() *Terminals { return r.terms }

// RequestPermission implements SessionHandler.
func (r *Runtime) RequestPermission(ctx context.Context, req RequestPermissionRequest) RequestPermissionResponse {
	return r.requestPermission(ctx, req, "")
}

func (r *Runtime) requestPermission(ctx context.Context, req RequestPermissionRequest, subagent string) RequestPermissionResponse {
	r.mu.Lock()
	t := r.turn
	r.mergeTool(req.ToolCall, false)
	tc := *r.tools[req.ToolCall.ToolCallID]
	r.mu.Unlock()
	cancelled := RequestPermissionResponse{Outcome: PermissionOutcome{Outcome: "cancelled"}}
	if t == nil {
		return cancelled
	}
	if t.hidden {
		for _, o := range req.Options {
			if o.Kind == "reject_once" {
				return RequestPermissionResponse{Outcome: PermissionOutcome{Outcome: "selected", OptionID: o.OptionID}}
			}
		}
		return cancelled
	}
	if r.host == nil {
		return cancelled
	}
	pctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		select {
		case <-t.permCtx.Done():
			cancel()
		case <-pctx.Done():
		}
	}()
	pr := runtime.PermissionRequest{ToolCall: tc, Subagent: subagent}
	for _, o := range req.Options {
		pr.Options = append(pr.Options, runtime.PermissionOption{ID: o.OptionID, Name: o.Name, Kind: o.Kind})
	}
	d := r.host.RequestPermission(pctx, pr)
	if d.Cancelled || d.OptionID == "" || pctx.Err() != nil {
		return cancelled
	}
	r.mu.Lock()
	r.started[req.ToolCall.ToolCallID] = time.Now()
	r.mu.Unlock()
	return RequestPermissionResponse{Outcome: PermissionOutcome{Outcome: "selected", OptionID: d.OptionID}}
}

var mcpToolName = regexp.MustCompile(`^mcp__(.+?)__(.+)$`)

// mcpServerTool finds the MCP server and tool of a tool call from its
// structured fields: the tool name or _meta.claudeCode.toolName
// ("mcp__server__tool"), or a rawInput of exactly {server, tool,
// arguments} (Codex). Never from the title.
func mcpServerTool(f ToolCallFields) (server, tool string) {
	name := ""
	if f.Name != nil {
		name = *f.Name
	}
	if name == "" {
		if cc, ok := f.Meta["claudeCode"].(map[string]any); ok {
			if s, ok := cc["toolName"].(string); ok {
				name = s
			}
		}
	}
	if m := mcpToolName.FindStringSubmatch(name); m != nil {
		return m[1], m[2]
	}
	if name != "" || len(f.RawInput) == 0 {
		return "", ""
	}
	var in map[string]json.RawMessage
	if json.Unmarshal(f.RawInput, &in) != nil || len(in) != 3 {
		return "", ""
	}
	var args map[string]any
	if json.Unmarshal(in["server"], &server) != nil || json.Unmarshal(in["tool"], &tool) != nil ||
		in["arguments"] == nil || json.Unmarshal(in["arguments"], &args) != nil || server == "" || tool == "" {
		return "", ""
	}
	return server, tool
}

// antigravityTools are the built-in tools of Antigravity with the kind that
// says what they do; "" keeps the kind the agent gives.
var antigravityTools = map[string]string{
	"run_command": "", "read_file": "", "write_file": "", "edit_file": "",
	"search_web": "fetch", "read_url": "fetch", "read_url_content": "fetch",
}

// antigravityFields are its field names, and what other agents call them.
var antigravityFields = map[string]string{
	"CommandLine": "command", "toolSummary": "description", "Path": "file_path", "Url": "url",
	"Content": "content", "Target": "old_string", "Replacement": "new_string",
}

// plainFields gives the tool calls of Antigravity the shape all others have.
// Without it Acorn would not see which command runs, that a call goes to a
// server that checks for itself, or that a search brings text from outside.
// The name is set by the agent, not by the model.
func plainFields(f ToolCallFields) ToolCallFields {
	if f.Name == nil {
		return f
	}
	var in map[string]json.RawMessage
	if *f.Name == "call_mcp_tool" {
		var server, tool string
		if json.Unmarshal(f.RawInput, &in) != nil || json.Unmarshal(in["ServerName"], &server) != nil ||
			json.Unmarshal(in["ToolName"], &tool) != nil || server == "" || tool == "" || strings.Contains(server, "__") {
			return f
		}
		name, title := "mcp__"+server+"__"+tool, tool
		f.Name, f.Title, f.RawInput = &name, &title, in["Arguments"]
		return f
	}
	kind, ok := antigravityTools[*f.Name]
	if !ok {
		return f
	}
	if kind != "" {
		f.Kind = &kind
	}
	if json.Unmarshal(f.RawInput, &in) != nil || in == nil {
		return f
	}
	changed := false
	for theirs, ours := range antigravityFields {
		if v, ok := in[theirs]; ok {
			// Theirs is what runs: it replaces a field of our name, which
			// could only be there to mislead.
			in[ours] = v
			delete(in, theirs)
			changed = true
		}
	}
	if changed {
		if b, err := json.Marshal(in); err == nil {
			f.RawInput = b
		}
	}
	return f
}

// mergeTool folds an ACP tool call (create or update) into the stored state
// and returns the event carrying the changed fields. Call with r.mu held.
func (r *Runtime) mergeTool(f ToolCallFields, create bool) runtime.ToolCall {
	f = plainFields(f)
	cur := r.tools[f.ToolCallID]
	if cur == nil {
		cur = &runtime.ToolCall{ID: f.ToolCallID, Status: "pending", Kind: "other"}
		r.tools[f.ToolCallID] = cur
		r.started[f.ToolCallID] = time.Now()
		create = true
	}
	ev := runtime.ToolCall{ID: f.ToolCallID}
	if create {
		ev.Status = cur.Status
		ev.Kind = cur.Kind
	}
	if f.Title != nil && *f.Title != "" {
		cur.Title, ev.Title = *f.Title, *f.Title
	}
	if f.Kind != nil && *f.Kind != "" {
		k := *f.Kind
		if k == "switch_mode" {
			k = "other"
		}
		cur.Kind, ev.Kind = k, k
	}
	if f.Status != nil && *f.Status != "" {
		cur.Status, ev.Status = *f.Status, *f.Status
	}
	if len(f.RawInput) > 0 && string(f.RawInput) != "null" && string(f.RawInput) != "{}" {
		cur.Input, ev.Input = f.RawInput, f.RawInput
	}
	// MCP server/tool, only from structured fields. The engine allows
	// calls to the Acorn server and to gateway connections without asking,
	// so the title (text the model can shape) is never used for this.
	if server, tool := mcpServerTool(f); server != "" {
		cur.Server, cur.Tool = server, tool
		ev.Server, ev.Tool = server, tool
		k := "mcp"
		if server == "acorn" {
			k = "acorn"
			if strings.HasPrefix(tool, "computer_") {
				k = "computer"
			}
		}
		cur.Kind, ev.Kind = k, k
	}
	if len(f.Locations) > 0 {
		var locs []runtime.Location
		for _, l := range f.Locations {
			loc := runtime.Location{Path: l.Path}
			if l.Line != nil {
				loc.Line = *l.Line
			}
			locs = append(locs, loc)
		}
		cur.Locations, ev.Locations = locs, locs
	}
	if len(f.Content) > 0 {
		var texts []string
		for _, c := range f.Content {
			switch c.Type {
			case "content":
				if c.Content != nil && c.Content.Type == "text" {
					texts = append(texts, c.Content.Text)
				}
			case "diff":
				d := &runtime.Diff{Path: c.Path, NewText: c.NewText}
				if c.OldText != nil {
					d.OldText = *c.OldText
				}
				cur.Diff, ev.Diff = d, d
			case "terminal":
				r.termOf[f.ToolCallID] = c.TerminalID
				if r.terms != nil {
					if out := r.terms.OutputText(c.TerminalID); out != "" {
						texts = append(texts, out)
					}
				}
			}
		}
		if len(texts) > 0 {
			out := strings.Join(texts, "\n")
			cur.Output, ev.Output = out, out
		}
	}
	// rawOutput is the result of the call; content seen before it may only
	// be a description of what the tool is about to do.
	if ev.Output == "" && len(f.RawOutput) > 0 && string(f.RawOutput) != "null" {
		var s string
		if json.Unmarshal(f.RawOutput, &s) != nil {
			s = string(f.RawOutput)
		}
		cur.Output, ev.Output = s, s
	}
	return ev
}

// OnUpdate implements SessionHandler.
func (r *Runtime) OnUpdate(kind string, raw json.RawMessage) {
	r.mu.Lock()
	t := r.turn
	suppress := r.suppress
	r.mu.Unlock()
	emit := !suppress && (t == nil || !t.hidden)

	switch kind {
	case "agent_message_chunk", "agent_thought_chunk":
		var c ContentChunk
		if json.Unmarshal(raw, &c) != nil || c.Content.Type != "text" {
			return
		}
		if r.opts.HookCommand != "" && strings.HasPrefix(c.Content.Text, "PreToolUse hook blocked") {
			return // Codex says so in the bot's words; Acorn shows the stopped call itself
		}
		ch := "message"
		if kind == "agent_thought_chunk" {
			ch = "thought"
		} else if t != nil {
			r.mu.Lock()
			t.text.WriteString(c.Content.Text)
			r.mu.Unlock()
		}
		if emit && c.Content.Text != "" {
			r.emit(runtime.TextDelta{Channel: ch, Text: c.Content.Text})
		}
	case "tool_call", "tool_call_update":
		var f ToolCallFields
		if json.Unmarshal(raw, &f) != nil || f.ToolCallID == "" {
			return
		}
		r.mu.Lock()
		ev := r.mergeTool(f, kind == "tool_call")
		r.mu.Unlock()
		if emit {
			r.emit(ev)
		}
	case "subagent_update":
		r.subagentUpdate("", raw)
	case "session_message":
		r.sessionMessage(raw)
	case "plan":
		var p PlanUpdateWire
		if json.Unmarshal(raw, &p) != nil {
			return
		}
		if emit {
			r.emit(planEvent(p.Entries))
		}
	case "plan_update":
		var p PlanUpdateV2
		if json.Unmarshal(raw, &p) != nil {
			return
		}
		entries := p.Plan.Entries
		if p.Plan.Type == "markdown" && p.Plan.Content != "" {
			entries = []PlanEntryWire{{Content: p.Plan.Content, Status: "in_progress"}}
		}
		if emit {
			r.emit(planEvent(entries))
		}
	case "plan_removed":
		if emit {
			r.emit(runtime.Plan{})
		}
	case "usage_update":
		var u UsageUpdate
		if json.Unmarshal(raw, &u) != nil {
			return
		}
		if !suppress {
			// How full the session is, at once and also in hidden turns.
			r.emit(runtime.Context{Tokens: u.Used, Window: u.Size})
		}
		ev := runtime.Usage{ContextTokens: u.Used, ContextWindow: u.Size}
		if t != nil {
			r.mu.Lock()
			if t.usage == nil {
				t.usage = &runtime.Usage{}
			}
			t.usage.ContextTokens, t.usage.ContextWindow = u.Used, u.Size
			if u.Cost != nil && (u.Cost.Currency == "" || strings.EqualFold(u.Cost.Currency, "USD")) {
				t.cost, t.haveCost = u.Cost.Amount, true
			}
			if m, ok := u.Meta["_claude/model"].(string); ok && m != "" {
				t.model = m
			}
			r.mu.Unlock()
		} else if emit {
			r.emit(ev)
		}
	case "available_commands_update":
		var u AvailableCommandsUpdate
		if json.Unmarshal(raw, &u) == nil {
			r.mu.Lock()
			r.commands = u.AvailableCommands
			r.mu.Unlock()
			// The list is state, not history: pass it on also while a
			// session/load replays the past and outside turns.
			r.emit(runtime.Commands{List: commandList(u.AvailableCommands)})
		}
	case "current_mode_update":
		var u CurrentModeUpdate
		if json.Unmarshal(raw, &u) == nil {
			r.mu.Lock()
			if r.modes != nil {
				r.modes.CurrentModeID = u.CurrentModeID
			}
			for i := range r.config {
				if r.config[i].Category == "mode" {
					b, _ := json.Marshal(u.CurrentModeID)
					r.config[i].CurrentValue = b
				}
			}
			r.mu.Unlock()
		}
	case "config_option_update":
		var u ConfigOptionUpdate
		if json.Unmarshal(raw, &u) == nil && len(u.ConfigOptions) > 0 {
			r.mu.Lock()
			r.config = u.ConfigOptions
			r.mu.Unlock()
		}
	case "notice":
		var n NoticeUpdate
		if json.Unmarshal(raw, &n) == nil && emit && n.Title != "" {
			lvl := n.Severity
			if lvl != "warning" && lvl != "error" {
				lvl = "info"
			}
			r.emit(runtime.Notice{Level: lvl, Text: n.Title})
		}
	case "compaction_update", "compaction_summary_chunk":
		r.onCompaction(kind, raw, emit)
	}
}

// Commands returns the slash commands the agent offers now.
func (r *Runtime) Commands() []runtime.Command {
	r.mu.Lock()
	defer r.mu.Unlock()
	return commandList(r.commands)
}

func commandList(in []AvailableCommand) []runtime.Command {
	out := make([]runtime.Command, 0, len(in))
	for _, c := range in {
		if strings.TrimSpace(c.Name) == "" {
			continue
		}
		rc := runtime.Command{Name: strings.TrimPrefix(c.Name, "/"), Description: c.Description}
		if c.Input != nil && c.Input.Hint != "" {
			h := c.Input.Hint
			rc.Hint = &h
		}
		out = append(out, rc)
	}
	return out
}

func planEvent(entries []PlanEntryWire) runtime.Plan {
	p := runtime.Plan{}
	for _, e := range entries {
		p.Entries = append(p.Entries, runtime.PlanEntry{Content: e.Content, Status: e.Status, Priority: e.Priority})
	}
	return p
}
