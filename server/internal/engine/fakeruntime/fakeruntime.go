package fakeruntime

import (
	"context"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"acorn/internal/domain"
	"acorn/internal/runtime"
)

type Script func(ctx context.Context, r *Runtime, req runtime.PromptRequest) (runtime.TurnResult, error)

type Factory struct {
	Kind         runtime.BrainKind
	AgentID      string
	Script       Script
	SetModelOK   bool
	SummaryText  string
	SummaryUsage *runtime.Usage
	Tokens       int
	OnSummary    func(ctx context.Context, instructions string) (string, error)
	Resume       bool
	OpenDelay    time.Duration
	Commands     []runtime.Command
	Steerable    bool
	SteerTooLate bool
	SteerAnswer  time.Duration
	OnSteer      func()
	OnStop       func(toolCallID string) error

	Review     func(prompt string) string
	ReviewTool string

	mu       sync.Mutex
	runtimes []*Runtime
	reviews  []string
}

func (f *Factory) Reviews() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.reviews...)
}

func (f *Factory) review(prompt string) string {
	f.mu.Lock()
	f.reviews = append(f.reviews, prompt)
	fn := f.Review
	f.mu.Unlock()
	if fn == nil {
		return `{"decision":"ask","reason":"The fake check always asks."}`
	}
	return fn(prompt)
}

func (f *Factory) Supports(b runtime.Brain) bool {
	if f.Kind != "" && b.Kind != f.Kind {
		return false
	}
	if f.AgentID != "" && b.AgentID != f.AgentID && b.Provider != f.AgentID {
		return false
	}
	return true
}

func (f *Factory) New(b runtime.Brain) (runtime.Runtime, error) {
	return &Runtime{f: f, Brain: b, cancelCh: make(chan struct{}), steerCh: make(chan []runtime.ContentBlock, 8)}, nil
}

func (f *Factory) Runtimes() []*Runtime {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]*Runtime(nil), f.runtimes...)
}

func (f *Factory) Last() *Runtime {
	rs := f.Runtimes()
	if len(rs) == 0 {
		return nil
	}
	return rs[len(rs)-1]
}

type Runtime struct {
	f     *Factory
	Brain runtime.Brain

	mu        sync.Mutex
	host      runtime.Host
	cfg       runtime.SessionConfig
	prompts   []runtime.PromptRequest
	models    []string
	closed    bool
	cancelCh  chan struct{}
	cancelled bool
	running   bool
	steered   [][]runtime.ContentBlock
	steerCh   chan []runtime.ContentBlock
}

func (r *Runtime) CanSteer() bool { return r.f.Steerable }

func (r *Runtime) Steer(ctx context.Context, content []runtime.ContentBlock) (err error) {
	if !r.f.Steerable {
		return runtime.ErrUnsupported
	}
	if r.f.OnSteer != nil {
		r.f.OnSteer()
	}
	defer func() {
		if err == nil {
			time.Sleep(r.f.SteerAnswer)
		}
	}()
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.running || r.f.SteerTooLate {
		return runtime.ErrNoTurn
	}
	r.steered = append(r.steered, content)
	select {
	case r.steerCh <- content:
	default:
	}
	return nil
}

func (r *Runtime) SteerCh() <-chan []runtime.ContentBlock { return r.steerCh }

func (r *Runtime) Steered() [][]runtime.ContentBlock {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([][]runtime.ContentBlock(nil), r.steered...)
}

func (r *Runtime) Open(ctx context.Context, cfg runtime.SessionConfig, host runtime.Host) (string, bool, error) {
	if d := r.f.OpenDelay; d > 0 {
		select {
		case <-time.After(d):
		case <-ctx.Done():
			return "", false, ctx.Err()
		}
	}
	if cfg.Bare {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.cfg, r.host = cfg, host
		return "review", false, nil
	}
	if r.f.Commands != nil {
		defer host.Emit(runtime.Commands{List: r.f.Commands})
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.cfg, r.host = cfg, host
	r.f.mu.Lock()
	if !slices.Contains(r.f.runtimes, r) {
		r.f.runtimes = append(r.f.runtimes, r)
	}
	r.f.mu.Unlock()
	if cfg.ResumeID != "" && r.f.Resume {
		return cfg.ResumeID, true, nil
	}
	return fmt.Sprintf("fake-%p", r), false, nil
}

func (r *Runtime) Prompt(ctx context.Context, req runtime.PromptRequest) (runtime.TurnResult, error) {
	r.mu.Lock()
	if r.cfg.Bare {
		host := r.host
		r.mu.Unlock()
		if r.f.ReviewTool != "" {
			host.Emit(runtime.ToolCall{ID: "t", Title: r.f.ReviewTool, Kind: "fetch", Status: "completed"})
		}
		return runtime.TurnResult{StopReason: runtime.StopEndTurn, FinalText: r.f.review(PromptText(req))}, nil
	}
	r.prompts = append(r.prompts, req)
	r.cancelCh = make(chan struct{})
	r.cancelled = false
	r.running = true
	script := r.f.Script
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		r.running = false
		r.mu.Unlock()
	}()
	if script == nil {
		script = Echo
	}
	return script(ctx, r, req)
}

func (r *Runtime) Cancel(ctx context.Context) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.cancelled {
		r.cancelled = true
		close(r.cancelCh)
	}
	return nil
}

func (r *Runtime) SetModel(ctx context.Context, model string, options map[string]string) error {
	if !r.f.SetModelOK {
		return runtime.ErrUnsupported
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.models = append(r.models, model)
	r.Brain.Model, r.Brain.Options = model, options
	return nil
}

func (r *Runtime) ConversationTokens() int { return r.f.Tokens }

func (r *Runtime) Summarize(ctx context.Context, instructions string) (string, error) {
	if r.f.OnSummary != nil {
		return r.f.OnSummary(ctx, instructions)
	}
	if r.f.SummaryText == "" {
		return "", runtime.ErrUnsupported
	}
	if u := r.f.SummaryUsage; u != nil {
		if h := r.Host(); h != nil {
			ev := *u
			ev.Source = runtime.UseSummary
			h.Emit(ev)
		}
	}
	return r.f.SummaryText, nil
}

func (r *Runtime) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.closed = true
	return nil
}

func (r *Runtime) Host() runtime.Host {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.host
}

func (r *Runtime) Config() runtime.SessionConfig {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cfg
}

func (r *Runtime) Prompts() []runtime.PromptRequest {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]runtime.PromptRequest(nil), r.prompts...)
}

func (r *Runtime) Models() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.models...)
}

func (r *Runtime) Closed() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.closed
}

func (r *Runtime) CancelCh() <-chan struct{} {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cancelCh
}

func (r *Runtime) Say(text string) {
	h := r.Host()
	words := strings.SplitAfter(text, " ")
	for _, w := range words {
		h.Emit(runtime.TextDelta{Channel: "message", Text: w})
	}
}

func PromptText(req runtime.PromptRequest) string {
	var b strings.Builder
	for _, c := range req.Content {
		if c.Type == "text" {
			b.WriteString(c.Text)
		}
	}
	return b.String()
}

func Echo(ctx context.Context, r *Runtime, req runtime.PromptRequest) (runtime.TurnResult, error) {
	text := "echo: " + PromptText(req)
	r.Say(text)
	return runtime.TurnResult{StopReason: runtime.StopEndTurn, FinalText: text}, nil
}

func WaitForCancel(ctx context.Context, r *Runtime, req runtime.PromptRequest) (runtime.TurnResult, error) {
	r.Say("working on it")
	select {
	case <-r.CancelCh():
	case <-ctx.Done():
	}
	return runtime.TurnResult{StopReason: runtime.StopCancelled}, nil
}

func WaitForSteer(ctx context.Context, r *Runtime, req runtime.PromptRequest) (runtime.TurnResult, error) {
	r.Say("working")
	select {
	case c := <-r.SteerCh():
		text := "steered: " + PromptText(runtime.PromptRequest{Content: c})
		r.Say(text)
		return runtime.TurnResult{StopReason: runtime.StopEndTurn, FinalText: text}, nil
	case <-r.CancelCh():
	case <-ctx.Done():
	}
	return runtime.TurnResult{StopReason: runtime.StopCancelled}, nil
}

func Gate(release <-chan struct{}) Script {
	return func(ctx context.Context, r *Runtime, req runtime.PromptRequest) (runtime.TurnResult, error) {
		select {
		case <-release:
		case <-r.CancelCh():
			return runtime.TurnResult{StopReason: runtime.StopCancelled}, nil
		case <-ctx.Done():
			return runtime.TurnResult{StopReason: runtime.StopCancelled}, nil
		}
		return Echo(ctx, r, req)
	}
}

func ToolWithPermission(tc runtime.ToolCall) Script {
	return func(ctx context.Context, r *Runtime, req runtime.PromptRequest) (runtime.TurnResult, error) {
		h := r.Host()
		tc.Status = "pending"
		h.Emit(tc)
		d := h.RequestPermission(ctx, runtime.PermissionRequest{ToolCall: tc, Options: []runtime.PermissionOption{
			{ID: "allow", Name: "Allow", Kind: "allow_once"},
			{ID: "always", Name: "Always", Kind: "allow_always"},
			{ID: "reject", Name: "Reject", Kind: "reject_once"},
		}})
		if d.Cancelled {
			return runtime.TurnResult{StopReason: runtime.StopCancelled}, nil
		}
		out := "denied:" + d.OptionID
		status := "failed"
		if d.OptionID == "allow" || d.OptionID == "always" {
			out, status = "allowed:"+d.OptionID, "completed"
		}
		h.Emit(runtime.ToolCall{ID: tc.ID, Status: status, Output: out})
		r.Say(out)
		return runtime.TurnResult{StopReason: runtime.StopEndTurn, FinalText: out}, nil
	}
}

func (r *Runtime) CanStop(tc runtime.ToolCall) bool {
	return r.f.OnStop != nil && (tc.Kind == "execute" || tc.WholeAgent != nil)
}

func (r *Runtime) StopWork(_ context.Context, id string) error {
	if r.f.OnStop == nil {
		return runtime.ErrUnsupported
	}
	return r.f.OnStop(id)
}

func SessionOf(cfg runtime.SessionConfig) domain.Session {
	parts := strings.Split(cfg.Env["ACORN_BOT_TOKEN"], "_")
	if len(parts) < 5 {
		return domain.Session{}
	}
	text, _ := hex.DecodeString(parts[3])
	return domain.ParseSession(string(text))
}
