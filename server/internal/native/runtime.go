package native

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"acorn/internal/acp"
	"acorn/internal/domain"
	"acorn/internal/runtime"
)

// RuntimeOptions configure a native runtime.
type RuntimeOptions struct {
	Provider     Provider
	ProviderKind string
	// WindowOf returns the context window of a model in tokens, 0 when the
	// provider did not say. Nil: it says so for none.
	WindowOf      func(model string) int
	ClientVersion string
	// HTTPClient is for the web tools (nil: one with a time limit).
	HTTPClient *http.Client
	// PriceOf estimates what one call cost, for providers that do not say it
	// (ok = false: the price of the model is not known). Optional.
	PriceOf func(model string, u ChatUsage) (usd float64, ok bool)
	// CheapBelow is the length of a prompt above which a model costs more,
	// 0 = the same price for all. Optional.
	CheapBelow func(model string) int
	// MaySpend returns an error when a spending limit stops the turn, which
	// cost usd so far. It is asked between two model calls. Optional.
	MaySpend func(ctx context.Context, botID string, usd float64) error
	// SearchKey is the key for Brave Search that a bot may use, "" when there
	// is none (websearch.go). use: a search follows. Optional.
	SearchKey func(ctx context.Context, botID string, use bool) string
}

// Runtime is the native agent loop. It implements runtime.Runtime. The
// history lives in memory only; ResumeID is ignored (the engine hands off).
type Runtime struct {
	opts   RuntimeOptions
	model  string
	effort string
	known  int // context window that the provider or the user gave, 0 = guess
	work   work

	cfg    runtime.SessionConfig
	host   runtime.Host
	tools  []*tool
	byName map[string]*tool
	conns  []*mcpConn

	mu      sync.Mutex
	history []Message
	cancel  context.CancelFunc
	running bool
	toolUse []ChatUsage     // model calls that tools made (websearch.go)
	allowed map[string]bool // tools allowed "always" in this session
	// steers are messages the user gave to the running turn; they go into
	// the history before the next model call. accepting is false once the
	// turn has decided to end (Steer then returns ErrNoTurn).
	steers    []Part
	accepting bool
}

var _ runtime.Runtime = (*Runtime)(nil)

// NewRuntime makes a native runtime for a brain.
func NewRuntime(b runtime.Brain, opts RuntimeOptions) *Runtime {
	opts.HTTPClient = cmp.Or(opts.HTTPClient, &http.Client{Timeout: time.Minute})
	r := &Runtime{opts: opts, allowed: map[string]bool{}}
	r.use(b.Model, b.Options)
	return r
}

// use sets the model and all of its options: what is not in them has the
// default of the provider.
func (r *Runtime) use(model string, options map[string]string) {
	r.model, r.effort, r.known = model, options["effort"], 0
	if r.opts.WindowOf != nil {
		r.known = r.opts.WindowOf(model)
	}
	if n, err := strconv.Atoi(options["contextWindow"]); err == nil && n > 0 {
		r.known = n
	}
}

// Open implements runtime.Runtime.
func (r *Runtime) Open(ctx context.Context, cfg runtime.SessionConfig, host runtime.Host) (string, bool, error) {
	if r.model == "" {
		return "", false, errors.New("native: no model selected")
	}
	r.cfg, r.host = cfg, host
	if cfg.WorkDir != "" {
		if err := os.MkdirAll(cfg.WorkDir, 0o755); err != nil {
			return "", false, err
		}
	}
	if !cfg.Bare && !cfg.Lean {
		web := r.opts.HTTPClient
		if cfg.WebClient != nil {
			web = cfg.WebClient(web)
		}
		r.tools = builtins{
			sh: acp.ShellOf(cfg), web: web,
			fs: acp.NewFSPolicy(cfg.WorkDir, cfg.SharedDir).WithReadOnly(cfg.ReadOnlyDirs...),
		}.tools()
		// A search runs at the provider, where the list of websites does not count.
		if t := r.webSearch(ctx); t != nil && !cfg.Limited {
			r.tools = append(r.tools, t)
		}
	}
	conns, mcpTools := connectMCP(ctx, cfg.MCPServers, r.opts.ClientVersion, func(msg string) {
		host.Emit(runtime.Notice{Level: "warning", Text: msg})
	})
	r.conns = conns
	r.tools = append(r.tools, mcpTools...)
	r.byName = map[string]*tool{}
	for _, t := range r.tools {
		r.byName[t.def.Name] = t
	}
	return "native-" + cfg.BotID, false, nil
}

// DeliversDenialNotes implements runtime.DenialNoter: the note of a denial
// is part of the tool result.
func (r *Runtime) DeliversDenialNotes() {}

// denialText is the tool result of a denied call.
func denialText(d runtime.PermissionDecision) string {
	note := strings.TrimSpace(d.Note)
	switch {
	case note != "" && d.FromAcorn:
		return note
	case note != "":
		return fmt.Sprintf("The user denied this action and wrote: %q. Do what they wrote; do not run the denied action.", note)
	}
	return "The user denied this action. Do not try the same thing in another form. Go on without it, or say what is blocked now."
}

func (r *Runtime) system() string {
	s := strings.TrimSpace(r.cfg.SystemPrompt)
	if r.cfg.WorkDir != "" {
		s += fmt.Sprintf("\n\nYour home folder on the server is %s. Built-in tools run there.", r.cfg.WorkDir)
	}
	return strings.TrimSpace(s)
}

func (r *Runtime) toolDefs() []ToolDef {
	var defs []ToolDef
	for _, t := range r.tools {
		defs = append(defs, t.def)
	}
	return defs
}

// window returns the context window in tokens.
func (r *Runtime) window() int {
	if r.known > 0 {
		return r.known
	}
	if w := defaultWindow(r.opts.ProviderKind, r.model); w > 0 {
		return w
	}
	return 128000
}

// workWindow is the part of the window that a conversation may fill. At OpenAI
// a longer prompt costs twice as much per token, in every step of a turn.
func (r *Runtime) workWindow() int {
	w := r.window()
	if r.opts.ProviderKind == domain.ProviderOpenAI && r.opts.CheapBelow != nil {
		if n := r.opts.CheapBelow(r.model); n > 0 {
			return min(w, n)
		}
	}
	return w
}

// defaultWindow guesses a model's context window when the provider does not
// report it.
func defaultWindow(kind, model string) int {
	m := strings.ToLower(model)
	switch {
	case strings.HasPrefix(m, "claude-"):
		if anthropicAdaptive(m) && !strings.Contains(m, "haiku-4") {
			return 1000000
		}
		return 200000
	case strings.Contains(m, "gemini"):
		return 1000000
	case strings.HasPrefix(m, "gpt-5"), strings.Contains(m, "/gpt-5"):
		return 400000
	case strings.HasPrefix(m, "gpt-4.1"):
		return 1000000
	case strings.HasPrefix(m, "o3"), strings.HasPrefix(m, "o4"):
		return 200000
	}
	if kind == domain.ProviderAnthropic {
		return 200000
	}
	return 0
}

// estimateTokens approximates tokens as characters / 4 (+ 1600 per image).
func estimateTokens(system string, tools []ToolDef, msgs []Message) int {
	n := len(system)
	for _, t := range tools {
		n += len(t.Name) + len(t.Description) + len(t.Schema)
	}
	imgs := 0
	for _, m := range msgs {
		for _, p := range m.Parts {
			n += len(p.Text) + len(p.Input) + 16
			if p.Type == "thinking" {
				n += len(p.Item)
			}
			if p.Type == "image" {
				imgs++
			}
			imgs += len(p.Images)
		}
	}
	return n/4 + imgs*1600
}

func contentParts(content []runtime.ContentBlock) []Part {
	var parts []Part
	for _, c := range content {
		switch c.Type {
		case "image":
			parts = append(parts, Part{Type: "image", MimeType: c.MimeType, Data: c.Data})
		case "resource_link":
			parts = append(parts, Part{Type: "text", Text: fmt.Sprintf("[Attached file: %s (%s)]", cmp.Or(c.Name, c.URI), c.URI)})
		default:
			parts = append(parts, Part{Type: "text", Text: c.Text})
		}
	}
	return parts
}

// CanSteer implements runtime.Steerer: the loop reads steered messages
// before each model call.
func (r *Runtime) CanSteer() bool { return true }

// Steer implements runtime.Steerer.
func (r *Runtime) Steer(ctx context.Context, content []runtime.ContentBlock) error {
	parts := contentParts(content)
	if len(parts) == 0 {
		return errors.New("native: empty message")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.running || !r.accepting {
		return runtime.ErrNoTurn
	}
	r.steers = append(r.steers, parts...)
	return nil
}

func userText(s string) Message {
	return Message{Role: "user", Parts: []Part{{Type: "text", Text: s}}}
}

func (r *Runtime) add(m Message) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.history = append(r.history, m)
}

func (r *Runtime) messages() []Message {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.history)
}

// injectSteers puts the steered messages into the history: with the tool
// results when the last message is the user's, else as a new message.
// Reports whether there were any.
func (r *Runtime) injectSteers() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.steers) == 0 {
		return false
	}
	parts := r.steers
	r.steers = nil
	if n := len(r.history); n > 0 && r.history[n-1].Role == "user" {
		last := r.history[n-1]
		last.Parts = append(append([]Part(nil), last.Parts...), parts...)
		r.history[n-1] = last
	} else {
		r.history = append(r.history, Message{Role: "user", Parts: parts})
	}
	return true
}

// endOrSteer is called when the model wants to end the turn: with steered
// messages waiting it takes them and the turn goes on (true); otherwise the
// turn stops taking messages.
func (r *Runtime) endOrSteer() bool {
	r.mu.Lock()
	r.accepting = len(r.steers) > 0
	r.mu.Unlock()
	return r.injectSteers()
}

func (r *Runtime) userMessage(req runtime.PromptRequest) Message {
	m := Message{Role: "user", Parts: contentParts(req.Content)}
	prefix := acp.HandoffText(req.Handoff)
	if prefix != "" {
		m.Parts = append([]Part{{Type: "text", Text: prefix}}, m.Parts...)
	}
	if len(m.Parts) == 0 {
		m.Parts = []Part{{Type: "text", Text: "(empty message)"}}
	}
	return m
}

// Cancel implements runtime.Runtime.
func (r *Runtime) Cancel(ctx context.Context) error {
	r.mu.Lock()
	c := r.cancel
	r.mu.Unlock()
	if c != nil {
		c()
	}
	return nil
}

// SetModel implements runtime.Runtime. The history stays; Anthropic drops
// thinking blocks it cannot read on its own.
func (r *Runtime) SetModel(ctx context.Context, model string, options map[string]string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.use(cmp.Or(model, r.model), options)
	return nil
}

// addUsage adds the usage of one model call to a turn's usage. The cost is
// estimated here, call by call: some models cost more for a long prompt, and
// the sum of a turn does not show how long each one was.
func (r *Runtime) addUsage(u *runtime.Usage, c ChatUsage) {
	source := runtime.CostByProvider
	if !c.CostKnown && r.opts.PriceOf != nil {
		source = runtime.CostEstimated
		c.CostUSD, c.CostKnown = r.opts.PriceOf(r.model, c)
	}
	if !c.CostKnown {
		source = ""
	}
	u.Add(runtime.Usage{InputTokens: c.InputTokens, OutputTokens: c.OutputTokens,
		CacheReadTokens: c.CacheReadTokens, CacheWriteTokens: c.CacheWriteTokens,
		CostUSD: c.CostUSD, CostKnown: c.CostKnown, CostSource: source})
}

// Close implements runtime.Runtime.
func (r *Runtime) Close() error {
	_ = r.Cancel(context.Background())
	for _, c := range r.conns {
		_ = c.session.Close()
	}
	r.conns = nil
	return nil
}
