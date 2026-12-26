// Package fakeruntime is a scripted runtime.Runtime for tests. A Script
// decides what each turn does: stream text, emit tool calls, ask for
// permission, or wait to be cancelled.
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

// Script runs one turn.
type Script func(ctx context.Context, r *Runtime, req runtime.PromptRequest) (runtime.TurnResult, error)

// Factory makes fake runtimes for brains with Kind/AgentID (or Provider).
type Factory struct {
	Kind    runtime.BrainKind // empty = any
	AgentID string            // empty = any
	// Script is used for every turn. Default: Echo.
	Script Script
	// SetModelOK makes SetModel succeed (else ErrUnsupported).
	SetModelOK bool
	// SummaryText is returned by Summarize ("" = ErrUnsupported).
	SummaryText string
	// SummaryUsage, when set, is emitted by Summarize (Source "summary").
	SummaryUsage *runtime.Usage
	// Resume makes Open report resumed=true when a ResumeID is given.
	Resume bool
	// OpenDelay makes Open take this long (a slow agent start); ctx ends it early.
	OpenDelay time.Duration
	// Commands, when set, are sent to the host as the session's slash
	// commands when it opens (like an ACP agent's available_commands_update).
	Commands []runtime.Command
	// Steerable makes the runtimes take messages during a turn
	// (runtime.Steerer); scripts read them with SteerCh.
	Steerable bool
	// SteerTooLate makes Steer answer ErrNoTurn, as when the turn ended
	// just before the message came.
	SteerTooLate bool
	// SteerAnswer is how long Steer takes to answer once the turn has the
	// message, as with an agent that answers late.
	SteerAnswer time.Duration
	// OnStop, when set, makes commands and subagents stoppable by themselves.
	OnStop func(toolCallID string) error

	// Review answers the safety check: it gets the prompt and returns the
	// JSON of the reviewer. nil = "ask". These sessions are not in Runtimes.
	Review func(prompt string) string
	// ReviewTool is a tool the reviewer uses without asking, as some agents
	// do for reading and searching.
	ReviewTool string

	mu       sync.Mutex
	runtimes []*Runtime
	reviews  []string
}

// Reviews returns the prompts of the safety checks so far.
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

// Supports implements runtime.Factory.
func (f *Factory) Supports(b runtime.Brain) bool {
	if f.Kind != "" && b.Kind != f.Kind {
		return false
	}
	if f.AgentID != "" && b.AgentID != f.AgentID && b.Provider != f.AgentID {
		return false
	}
	return true
}

// New implements runtime.Factory.
func (f *Factory) New(b runtime.Brain) (runtime.Runtime, error) {
	return &Runtime{f: f, Brain: b, cancelCh: make(chan struct{}), steerCh: make(chan []runtime.ContentBlock, 8)}, nil
}

// Runtimes returns every session opened so far, without those of the reviewer.
func (f *Factory) Runtimes() []*Runtime {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]*Runtime(nil), f.runtimes...)
}

// Last returns the newest runtime (nil if none).
func (f *Factory) Last() *Runtime {
	rs := f.Runtimes()
	if len(rs) == 0 {
		return nil
	}
	return rs[len(rs)-1]
}

// Runtime is one fake session.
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

// CanSteer implements runtime.Steerer.
func (r *Runtime) CanSteer() bool { return r.f.Steerable }

// Steer implements runtime.Steerer: the content goes to SteerCh while a turn
// runs, else ErrNoTurn.
func (r *Runtime) Steer(ctx context.Context, content []runtime.ContentBlock) (err error) {
	if !r.f.Steerable {
		return runtime.ErrUnsupported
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

// SteerCh receives the messages steered into the running turn.
func (r *Runtime) SteerCh() <-chan []runtime.ContentBlock { return r.steerCh }

// Steered returns every message steered so far.
func (r *Runtime) Steered() [][]runtime.ContentBlock {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([][]runtime.ContentBlock(nil), r.steered...)
}

// Open implements runtime.Runtime.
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

// Prompt implements runtime.Runtime.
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

// Cancel implements runtime.Runtime.
func (r *Runtime) Cancel(ctx context.Context) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.cancelled {
		r.cancelled = true
		close(r.cancelCh)
	}
	return nil
}

// SetModel implements runtime.Runtime.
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

// Summarize implements runtime.Runtime.
func (r *Runtime) Summarize(ctx context.Context, instructions string) (string, error) {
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

// Close implements runtime.Runtime.
func (r *Runtime) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.closed = true
	return nil
}

// --- helpers for scripts and assertions ---

// Host returns the host given to Open.
func (r *Runtime) Host() runtime.Host {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.host
}

// Config returns the session config given to Open.
func (r *Runtime) Config() runtime.SessionConfig {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cfg
}

// Prompts returns all prompts so far.
func (r *Runtime) Prompts() []runtime.PromptRequest {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]runtime.PromptRequest(nil), r.prompts...)
}

// Models returns the models set with SetModel.
func (r *Runtime) Models() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.models...)
}

// Closed reports whether Close was called.
func (r *Runtime) Closed() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.closed
}

// CancelCh is closed when Cancel is called during the current turn.
func (r *Runtime) CancelCh() <-chan struct{} {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cancelCh
}

// Say streams text in a few deltas.
func (r *Runtime) Say(text string) {
	h := r.Host()
	words := strings.SplitAfter(text, " ")
	for _, w := range words {
		h.Emit(runtime.TextDelta{Channel: "message", Text: w})
	}
}

// PromptText returns the text of the prompt's blocks.
func PromptText(req runtime.PromptRequest) string {
	var b strings.Builder
	for _, c := range req.Content {
		if c.Type == "text" {
			b.WriteString(c.Text)
		}
	}
	return b.String()
}

// Echo answers "echo: <prompt text>".
func Echo(ctx context.Context, r *Runtime, req runtime.PromptRequest) (runtime.TurnResult, error) {
	text := "echo: " + PromptText(req)
	r.Say(text)
	return runtime.TurnResult{StopReason: runtime.StopEndTurn, FinalText: text}, nil
}

// WaitForCancel blocks until Cancel or ctx ends, then reports cancelled.
func WaitForCancel(ctx context.Context, r *Runtime, req runtime.PromptRequest) (runtime.TurnResult, error) {
	r.Say("working on it")
	select {
	case <-r.CancelCh():
	case <-ctx.Done():
	}
	return runtime.TurnResult{StopReason: runtime.StopCancelled}, nil
}

// WaitForSteer says "working", waits for a steered message (or a cancel),
// then answers "steered: <its text>".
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

// Gate returns a script that blocks each turn until release receives a
// value, then echoes.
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

// ToolWithPermission emits a tool call, asks for permission, and reports
// the outcome as text: "allowed:<optionId>" or "denied:<optionId>".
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

// CanStop implements runtime.WorkStopper: shell commands and subagents.
func (r *Runtime) CanStop(tc runtime.ToolCall) bool {
	return r.f.OnStop != nil && (tc.Kind == "execute" || tc.Agent != nil)
}

// StopWork implements runtime.WorkStopper with the factory's OnStop.
func (r *Runtime) StopWork(_ context.Context, id string) error {
	if r.f.OnStop == nil {
		return runtime.ErrUnsupported
	}
	return r.f.OnStop(id)
}

// SessionOf is the session that a runtime was opened for. The bot's token
// names it.
func SessionOf(cfg runtime.SessionConfig) domain.Session {
	parts := strings.Split(cfg.Env["ACORN_BOT_TOKEN"], "_") // acb_<bot>_<gen>_<session>_<mac>
	if len(parts) < 5 {
		return domain.Session{}
	}
	text, _ := hex.DecodeString(parts[3])
	return domain.ParseSession(string(text))
}
