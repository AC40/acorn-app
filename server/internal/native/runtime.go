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

type RuntimeOptions struct {
	Provider      Provider
	ProviderKind  string
	WindowOf      func(model string) int
	ClientVersion string
	HTTPClient    *http.Client
	PriceOf       func(model string, u ChatUsage) (usd float64, ok bool)
	CheapBelow    func(model string) int
	MaySpend      func(ctx context.Context, botID string, usd float64) error
	SearchKey     func(ctx context.Context, botID string, use bool) string
}

type Runtime struct {
	opts   RuntimeOptions
	model  string
	effort string
	known  int
	work   work

	cfg    runtime.SessionConfig
	host   runtime.Host
	tools  []*tool
	byName map[string]*tool
	conns  []*mcpConn

	mu        sync.Mutex
	history   []Message
	cancel    context.CancelFunc
	running   bool
	toolUse   []ChatUsage
	allowed   map[string]bool
	steers    []Part
	accepting bool

	reported     int
	reportedUpTo int
	olderMissing bool
}

var _ runtime.Runtime = (*Runtime)(nil)

func NewRuntime(b runtime.Brain, opts RuntimeOptions) *Runtime {
	opts.HTTPClient = cmp.Or(opts.HTTPClient, &http.Client{Timeout: time.Minute})
	r := &Runtime{opts: opts, allowed: map[string]bool{}}
	r.use(b.Model, b.Options)
	return r
}

func (r *Runtime) use(model string, options map[string]string) {
	r.model, r.effort, r.known = model, options["effort"], 0
	if r.opts.WindowOf != nil {
		r.known = r.opts.WindowOf(model)
	}
	if n, err := strconv.Atoi(options["contextWindow"]); err == nil && n > 0 {
		r.known = n
	}
}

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
	if !cfg.Bare {
		web := r.opts.HTTPClient
		if cfg.WebClient != nil {
			web = cfg.WebClient(web)
		}
		r.tools = builtins{
			sh: acp.ShellOf(cfg), web: web,
			fs: acp.NewFSPolicy(cfg.WorkDir, cfg.SharedDir).WithReadOnly(cfg.ReadOnlyDirs...),
		}.tools()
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

func (r *Runtime) DeliversDenialNotes() {}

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

func (r *Runtime) CanSteer() bool { return true }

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

func (r *Runtime) endOrSteer() bool {
	r.mu.Lock()
	r.accepting = len(r.steers) > 0
	r.mu.Unlock()
	return r.injectSteers()
}

func (r *Runtime) userMessage(req runtime.PromptRequest) Message {
	m := Message{Role: "user", Parts: contentParts(req.Content)}
	prefix := acp.HandoffText(req.Handoff)
	if h := req.Handoff; h != nil {
		r.olderMissing = h.Missing || strings.Contains(h.Summary, runtime.OlderMissing)
	}
	if prefix != "" {
		m.Parts = append([]Part{{Type: "text", Text: prefix}}, m.Parts...)
	}
	if len(m.Parts) == 0 {
		m.Parts = []Part{{Type: "text", Text: "(empty message)"}}
	}
	return m
}

func (r *Runtime) Cancel(ctx context.Context) error {
	r.mu.Lock()
	c := r.cancel
	r.mu.Unlock()
	if c != nil {
		c()
	}
	return nil
}

func (r *Runtime) SetModel(ctx context.Context, model string, options map[string]string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.use(cmp.Or(model, r.model), options)
	return nil
}

func (r *Runtime) addUsage(u *runtime.Usage, c ChatUsage) {
	source := runtime.CostByProvider
	if !c.CostKnown && r.opts.PriceOf != nil {
		source = runtime.CostEstimated
		c.CostUSD, c.CostKnown = r.opts.PriceOf(r.model, c)
	}
	if !c.CostKnown {
		source = ""
	}
	u.Add(runtime.Usage{InputTokensWithCache: c.InputTokens, OutputTokens: c.OutputTokens,
		CacheReadTokens: c.CacheReadTokens, CacheWriteTokens: c.CacheWriteTokens,
		CostUSD: c.CostUSD, CostKnown: c.CostKnown, CostSource: source})
}

func (r *Runtime) Close() error {
	_ = r.Cancel(context.Background())
	for _, c := range r.conns {
		_ = c.session.Close()
	}
	r.conns = nil
	return nil
}
