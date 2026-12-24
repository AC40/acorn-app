package native

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"

	"acorn/internal/acp"
	"acorn/internal/runtime"
)

// RuntimeOptions configure a native runtime.
type RuntimeOptions struct {
	Provider     Provider
	ProviderKind string
	// ContextWindow of the model in tokens (0 = guess from the model id).
	ContextWindow int
	// WindowOf returns the context window of a model, 0 when the provider
	// did not say (used when the model changes).
	WindowOf func(model string) int
	// CompactAt is the share of the window that triggers compaction
	// (default 0.75).
	CompactAt float64
	// MaxSteps caps model calls per turn (default 100).
	MaxSteps int
	// NoLastLook turns off the one hidden question "is anything left to
	// try?" that a model gets when it ends a turn in which a tool failed.
	NoLastLook    bool
	MaxTokens     int
	ClientVersion string
	HTTPClient    *http.Client
	// NoBuiltinTools turns off bash/read/write/edit/list/fetch.
	NoBuiltinTools bool
}

// Runtime is the native agent loop. It implements runtime.Runtime. The
// history lives in memory only; ResumeID is ignored (the engine hands off).
type Runtime struct {
	opts   RuntimeOptions
	model  string
	effort string
	failed int // tool calls that ran and failed, over the session
	work   work

	cfg    runtime.SessionConfig
	host   runtime.Host
	env    []string
	tools  []*tool
	byName map[string]*tool
	conns  []*mcpConn

	mu      sync.Mutex
	history []Message
	cancel  context.CancelFunc
	running bool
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
	if opts.CompactAt == 0 {
		opts.CompactAt = 0.75
	}
	if opts.MaxSteps == 0 {
		opts.MaxSteps = 100
	}
	r := &Runtime{opts: opts, model: b.Model, allowed: map[string]bool{}}
	r.applyOptions(b.Options)
	return r
}

func (r *Runtime) applyOptions(o map[string]string) {
	if v, ok := o["effort"]; ok {
		r.effort = v
	}
	if v, ok := o["contextWindow"]; ok {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			r.opts.ContextWindow = n
		}
	}
}

// History returns a copy of the conversation (for tests and debugging).
func (r *Runtime) History() []Message {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]Message(nil), r.history...)
}

// Open implements runtime.Runtime.
func (r *Runtime) Open(ctx context.Context, cfg runtime.SessionConfig, host runtime.Host) (string, bool, error) {
	if r.opts.Provider == nil {
		return "", false, errors.New("native: no provider")
	}
	if r.model == "" {
		return "", false, errors.New("native: no model selected")
	}
	r.cfg, r.host = cfg, host
	if cfg.WorkDir != "" {
		if err := os.MkdirAll(cfg.WorkDir, 0o755); err != nil {
			return "", false, err
		}
	}
	r.env = acp.BuildEnv(os.Environ(), cfg.Env)
	if !r.opts.NoBuiltinTools && !cfg.Bare && !cfg.Lean {
		r.tools = builtinTools(cfg.WorkDir, r.env, acp.NewFSPolicy(cfg.WorkDir).WithReadOnly(cfg.ReadOnlyDirs...), r.opts.HTTPClient, cfg.Wrap)
	}
	conns, mcpTools := connectMCP(ctx, cfg.MCPServers, r.env, r.opts.ClientVersion, cfg.Wrap, func(msg string) {
		r.emit(runtime.Notice{Level: "warning", Text: msg})
	})
	r.conns = conns
	r.tools = append(r.tools, mcpTools...)
	r.byName = map[string]*tool{}
	for _, t := range r.tools {
		r.byName[t.def.Name] = t
	}
	return "native-" + cfg.BotID, false, nil
}

func (r *Runtime) emit(e runtime.Event) {
	if r.host != nil {
		r.host.Emit(e)
	}
}

// lastLookDone is the model's answer to the last look when nothing is left.
const lastLookDone = "ALL_DONE"

// lastLookPrompt is put to the model once, when it wants to end a turn in
// which a tool call failed. Weaker models tend to report the first obstacle
// and stop; the question makes them look for another way first. The user
// sees neither the question nor an ALL_DONE answer.
const lastLookPrompt = `[Check from Acorn. The user does not see this message or a reply of ` + lastLookDone + `.]

In this turn at least one command or tool call failed. Read the user's request once more.

- If every part of it is done and checked, reply with only: ` + lastLookDone + `
- If a part is not done and you have tried what can be tried, and your answer already says exactly what blocks it, reply with only: ` + lastLookDone + `
- If a way is left that you have not tried, take it now: look one level above what is missing (the folder, the index of the URL), read --help, the README or the script itself, run the step that has to come first, use another tool or source. Do not make up missing input. Then give the user the result.

An action that the user denied stays denied.`

// lastLookAnswerPrompt asks for the answer when the model worked on after
// the last look and then only said ALL_DONE.
const lastLookAnswerPrompt = `[Check from Acorn. The user does not see this message.]

You did more work after your last answer to the user, so that answer is out of date. Write the answer for the user now: what is done, and the result they asked for. The user sees this next message. Do not write ` + lastLookDone + `.`

func (r *Runtime) failures() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.failed
}

// DeliversDenialNotes implements runtime.DenialNoter: the note of a denial
// is part of the tool result.
func (r *Runtime) DeliversDenialNotes() {}

// denialText is the tool result of a denied call.
func denialText(note string) string {
	if strings.HasPrefix(note, "Acorn's safety check") {
		return note
	}
	if note = strings.TrimSpace(note); note != "" {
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
	if r.opts.ContextWindow > 0 {
		return r.opts.ContextWindow
	}
	if w := defaultWindow(r.opts.ProviderKind, r.model); w > 0 {
		return w
	}
	return 128000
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
	if kind == "anthropic" {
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
			parts = append(parts, Part{Type: "text", Text: fmt.Sprintf("[Attached file: %s (%s)]", firstOf(c.Name, c.URI), c.URI)})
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

// injectSteers puts the steered messages into the history: with the tool
// results when the last message is the user's, else as a new message.
// Called before a model call. Reports whether there were any.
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
	if len(r.steers) == 0 {
		r.accepting = false
		r.mu.Unlock()
		return false
	}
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

// Prompt implements runtime.Runtime.
func (r *Runtime) Prompt(ctx context.Context, req runtime.PromptRequest) (runtime.TurnResult, error) {
	r.mu.Lock()
	if r.running {
		r.mu.Unlock()
		return runtime.TurnResult{}, errors.New("native: a turn is already running")
	}
	ctx, cancel := context.WithCancel(ctx)
	r.cancel, r.running, r.accepting, r.steers = cancel, true, true, nil
	r.history = append(r.history, r.userMessage(req))
	r.mu.Unlock()
	defer func() {
		cancel()
		// Steered messages the turn did not reach (it was stopped, or it
		// failed) stay in the history: the next turn reads them.
		r.injectSteers()
		r.mu.Lock()
		r.running, r.accepting, r.cancel, r.steers = false, false, nil, nil
		r.mu.Unlock()
	}()

	var final string
	var usage runtime.Usage
	// The last look (see lastLookPrompt): asked at most once per turn, when
	// the model wants to stop after a tool call failed. From then on the text
	// of each model call is held back until the call is over, because an
	// answer of ALL_DONE is not for the user.
	failedBefore := r.failures()
	looked := false // the question was asked
	hold := false   // text is held back until the call is over
	lookAt := 0     // length of the history just before the question
	var held []runtime.TextDelta
	for step := 0; step < r.opts.MaxSteps; step++ {
		if !hold {
			r.injectSteers()
		}
		_ = r.maybeCompact(ctx) // it reports a failure itself (runtime.Compaction)
		r.mu.Lock()
		msgs := append([]Message(nil), r.history...)
		r.mu.Unlock()
		resp, err := r.opts.Provider.Chat(ctx, ChatRequest{
			Model: r.model, System: r.system(), Messages: msgs, Tools: r.toolDefs(), MaxTokens: r.opts.MaxTokens, Effort: r.effort,
		}, func(ev StreamEvent) {
			ch := "message"
			if ev.Type == "thinking" {
				ch = "thought"
			}
			if hold {
				held = append(held, runtime.TextDelta{Channel: ch, Text: ev.Text})
				return
			}
			r.emit(runtime.TextDelta{Channel: ch, Text: ev.Text})
		})
		if hold && err == nil && len(resp.Message.ToolUses()) == 0 && strings.Contains(resp.Message.TextOf(), lastLookDone) {
			held = nil
			addChatUsage(&usage, resp.Usage)
			r.mu.Lock()
			worked := len(r.history) > lookAt+1
			if !worked {
				// Nothing was left to try: the answer the user has stands,
				// and the question leaves no trace in the history.
				r.history = r.history[:lookAt]
			} else {
				r.history = append(r.history, resp.Message)
			}
			r.mu.Unlock()
			if !worked {
				r.emit(usage)
				return runtime.TurnResult{StopReason: runtime.StopEndTurn, FinalText: final}, nil
			}
			// The model did more work after its answer and then only said
			// ALL_DONE: the user still needs to hear how it ended.
			hold = false
			r.mu.Lock()
			r.history = append(r.history, Message{Role: "user", Parts: []Part{{Type: "text", Text: lastLookAnswerPrompt}}})
			r.mu.Unlock()
			continue
		}
		for _, d := range held {
			r.emit(d)
		}
		held = nil
		addChatUsage(&usage, resp.Usage)
		usage.ContextTokens = resp.Usage.InputTokens + resp.Usage.OutputTokens
		usage.ContextWindow = r.window()
		if err == nil {
			// The guessed window is good enough to decide when to compact, but
			// it is not shown to the user as a fact.
			r.emit(runtime.Context{Tokens: usage.ContextTokens, Window: r.opts.ContextWindow})
		}
		if err != nil {
			if ctx.Err() != nil {
				r.keepPartial(resp.Message)
				r.emit(usage)
				return runtime.TurnResult{StopReason: runtime.StopCancelled, FinalText: firstOf(resp.Message.TextOf(), final)}, nil
			}
			r.emit(usage) // calls before the failed one were paid for
			return runtime.TurnResult{StopReason: runtime.StopEndTurn, FinalText: final}, err
		}
		r.mu.Lock()
		r.history = append(r.history, resp.Message)
		r.mu.Unlock()
		if t := strings.TrimSpace(resp.Message.TextOf()); t != "" {
			final = t
		}
		uses := resp.Message.ToolUses()
		if len(uses) == 0 {
			if !hold && resp.StopReason != "refusal" && ctx.Err() == nil && r.endOrSteer() {
				// The user steered: the model answers that in this turn.
				continue
			}
			r.mu.Lock()
			r.accepting = false // the turn ends (or only the last look is left)
			r.mu.Unlock()
			stop := runtime.StopEndTurn
			switch resp.StopReason {
			case "max_tokens":
				stop = runtime.StopMaxTokens
			case "refusal":
				stop = runtime.StopRefusal
			}
			if stop == runtime.StopEndTurn && !looked && !r.opts.NoLastLook && r.failures() > failedBefore && ctx.Err() == nil {
				looked, hold = true, true
				r.mu.Lock()
				lookAt = len(r.history)
				r.history = append(r.history, Message{Role: "user", Parts: []Part{{Type: "text", Text: lastLookPrompt}}})
				r.mu.Unlock()
				continue
			}
			r.emit(usage)
			return runtime.TurnResult{StopReason: stop, FinalText: final}, nil
		}
		results := r.runTools(ctx, uses, resp.StopReason == "max_tokens")
		r.mu.Lock()
		r.history = append(r.history, Message{Role: "user", Parts: results})
		r.mu.Unlock()
		if ctx.Err() != nil {
			r.emit(usage)
			return runtime.TurnResult{StopReason: runtime.StopCancelled, FinalText: final}, nil
		}
	}
	r.emit(usage)
	return runtime.TurnResult{StopReason: runtime.StopMaxTurnRequests, FinalText: final}, nil
}

// keepPartial stores the text of an interrupted answer (without tool calls,
// which would need results).
func (r *Runtime) keepPartial(m Message) {
	if t := m.TextOf(); strings.TrimSpace(t) != "" {
		r.mu.Lock()
		r.history = append(r.history, Message{Role: "assistant", Parts: []Part{{Type: "text", Text: t + "\n\n[interrupted]"}}})
		r.mu.Unlock()
	}
}

func (r *Runtime) runTools(ctx context.Context, uses []Part, truncated bool) []Part {
	var results []Part
	for _, u := range uses {
		if ctx.Err() != nil {
			results = append(results, Part{Type: "tool_result", ToolID: u.ToolID, Text: "Cancelled by the user.", IsError: true})
			continue
		}
		res := r.runTool(ctx, u, truncated)
		results = append(results, Part{Type: "tool_result", ToolID: u.ToolID, Text: res.Text, IsError: res.IsError, Images: res.Images})
	}
	return results
}

func (r *Runtime) runTool(ctx context.Context, u Part, truncated bool) toolResult {
	t := r.byName[u.ToolName]
	ev := runtime.ToolCall{ID: u.ToolID, Title: u.ToolName, Kind: "other", Status: "pending", Input: u.Input}
	if t != nil {
		ev.Kind, ev.Server, ev.Tool = t.kind, t.server, t.name
		if title := t.title(u.Input); strings.TrimSpace(title) != "" {
			ev.Title = title
		}
	}
	r.emit(ev)
	fail := func(msg string) toolResult {
		r.emit(runtime.ToolCall{ID: u.ToolID, Status: "failed", Output: msg})
		return toolResult{Text: msg, IsError: true}
	}
	if t == nil {
		return fail("Unknown tool " + u.ToolName)
	}
	if truncated || !json.Valid(u.Input) {
		return fail("The tool input was cut off or is not valid JSON. Send the call again with complete input.")
	}
	if t.ask && !r.isAllowed(t.def.Name) {
		d := r.host.RequestPermission(ctx, runtime.PermissionRequest{
			ToolCall: ev,
			Options: []runtime.PermissionOption{
				{ID: "allow_once", Name: "Allow", Kind: "allow_once"},
				{ID: "allow_always", Name: "Always allow " + t.def.Name, Kind: "allow_always"},
				{ID: "reject_once", Name: "Deny", Kind: "reject_once"},
			},
		})
		switch {
		case d.Cancelled || ctx.Err() != nil:
			return fail("Cancelled by the user.")
		case d.OptionID == "allow_always":
			r.mu.Lock()
			r.allowed[t.def.Name] = true
			r.mu.Unlock()
		case d.OptionID == "allow_once":
		default:
			return fail(denialText(d.Note))
		}
	}
	r.emit(runtime.ToolCall{ID: u.ToolID, Status: "in_progress"})
	res := r.runStoppable(ctx, t, u)
	done := runtime.ToolCall{ID: u.ToolID, Status: "completed", Output: res.Text, Diff: res.Diff, Locations: res.Locs}
	if res.IsError {
		done.Status = "failed"
		if ctx.Err() == nil {
			r.mu.Lock()
			r.failed++ // a call that ran and failed; denials and Stop do not count
			r.mu.Unlock()
		}
	}
	r.emit(done)
	return res
}

func (r *Runtime) isAllowed(name string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.allowed[name]
}

// Compaction.

const compactPrompt = "The conversation above is getting long. Write a summary of it that lets you continue the work without the original messages: the user's goals and preferences, decisions, facts learned, files and resources touched, tool results that still matter, open tasks and next steps. Be complete but compact. Reply with the summary only."

func (r *Runtime) maybeCompact(ctx context.Context) error {
	r.mu.Lock()
	msgs := append([]Message(nil), r.history...)
	r.mu.Unlock()
	w := r.window()
	if estimateTokens(r.system(), r.toolDefs(), msgs) < int(float64(w)*r.opts.CompactAt) {
		return nil
	}
	return r.compact(ctx, msgs, w)
}

// splitForCompaction returns the index where the kept tail starts: a user
// message that is not a tool result, so tool_use/tool_result pairs stay
// together. The tail holds at most keepTokens.
func splitForCompaction(msgs []Message, keepTokens int) int {
	cut := len(msgs)
	for i := len(msgs) - 1; i > 0; i-- {
		if estimateTokens("", nil, msgs[i:]) > keepTokens {
			break
		}
		if msgs[i].Role == "user" && !isToolResults(msgs[i]) {
			cut = i
		}
	}
	if cut == len(msgs) {
		// Keep at least the last real user message.
		for i := len(msgs) - 1; i > 0; i-- {
			if msgs[i].Role == "user" && !isToolResults(msgs[i]) {
				return i
			}
		}
		return len(msgs)
	}
	return cut
}

func isToolResults(m Message) bool {
	for _, p := range m.Parts {
		if p.Type == "tool_result" {
			return true
		}
	}
	return false
}

func (r *Runtime) compact(ctx context.Context, msgs []Message, window int) error {
	cut := splitForCompaction(msgs, window/4)
	if cut <= 1 || cut >= len(msgs) {
		return nil
	}
	old := msgs[:cut]
	r.emit(runtime.Compaction{Status: "started"})
	summary, err := r.summarizeMessages(ctx, old, compactPrompt, "")
	if err != nil {
		r.emit(runtime.Compaction{Status: "failed", Error: err.Error()})
		return err
	}
	r.replaceWithSummary(cut, summary)
	r.emit(runtime.Compaction{Status: "completed", Summary: summary})
	return nil
}

// replaceWithSummary puts a summary in place of the first cut messages.
func (r *Runtime) replaceWithSummary(cut int, summary string) {
	head := []Message{
		{Role: "user", Parts: []Part{{Type: "text", Text: "<conversation_summary>\n" + summary + "\n</conversation_summary>\n\nThis summary replaces the earlier part of our conversation."}}},
		{Role: "assistant", Parts: []Part{{Type: "text", Text: "Understood. I will continue from this summary."}}},
	}
	r.mu.Lock()
	// The history may have grown meanwhile only at the end.
	tail := r.history[cut:]
	r.history = append(head, tail...)
	r.mu.Unlock()
}

// keepOnCompact is how much of the end of the conversation a compaction the
// user asked for keeps word for word, in tokens.
const keepOnCompact = 4000

var _ runtime.Compactor = (*Runtime)(nil)

// Compact implements runtime.Compactor. It runs between turns.
func (r *Runtime) Compact(ctx context.Context) (string, error) {
	r.mu.Lock()
	msgs := append([]Message(nil), r.history...)
	running := r.running
	r.mu.Unlock()
	if running {
		return "", errors.New("native: a turn is running")
	}
	cut := splitForCompaction(msgs, keepOnCompact)
	if cut <= 1 {
		cut = len(msgs) // one long exchange: all of it goes into the summary
	}
	if cut < 2 || estimateTokens("", nil, msgs[:cut]) < 200 {
		return "", runtime.ErrNothingToCompact
	}
	summary, err := r.summarizeMessages(ctx, msgs[:cut], compactPrompt, "summary")
	if err != nil {
		return "", err
	}
	r.replaceWithSummary(cut, summary)
	r.emit(runtime.Context{}) // known again after the next call
	return summary, nil
}

// summarizeMessages asks the model for a summary. Its usage is emitted with
// the given source ("" inside a turn, "summary" for a handoff summary).
func (r *Runtime) summarizeMessages(ctx context.Context, msgs []Message, instructions, source string) (string, error) {
	// The summary request must end with a user message; if the history ends
	// with one, add the instructions to it.
	req := append([]Message(nil), msgs...)
	if n := len(req); n > 0 && req[n-1].Role == "user" {
		last := req[n-1]
		last.Parts = append(append([]Part(nil), last.Parts...), Part{Type: "text", Text: "\n\n" + instructions})
		req[n-1] = last
	} else {
		req = append(req, Message{Role: "user", Parts: []Part{{Type: "text", Text: instructions}}})
	}
	resp, err := r.opts.Provider.Chat(ctx, ChatRequest{Model: r.model, System: r.system(), Messages: req, MaxTokens: 16000}, nil)
	if resp.Usage.InputTokens+resp.Usage.OutputTokens > 0 || resp.Usage.CostKnown {
		u := runtime.Usage{Source: source}
		addChatUsage(&u, resp.Usage)
		r.emit(u)
	}
	if err != nil {
		return "", err
	}
	s := strings.TrimSpace(resp.Message.TextOf())
	if s == "" {
		return "", errors.New("the model returned an empty summary")
	}
	return s, nil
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
	if model != "" {
		r.model = model
		r.opts.ContextWindow = 0
		if r.opts.WindowOf != nil {
			r.opts.ContextWindow = r.opts.WindowOf(model)
		}
	}
	r.applyOptions(options)
	return nil
}

// Summarize implements runtime.Runtime.
func (r *Runtime) Summarize(ctx context.Context, instructions string) (string, error) {
	if instructions == "" {
		instructions = acp.SummaryInstructions
	}
	r.mu.Lock()
	msgs := append([]Message(nil), r.history...)
	r.mu.Unlock()
	if len(msgs) == 0 {
		return "", errors.New("native: nothing to summarize yet")
	}
	return r.summarizeMessages(ctx, msgs, instructions, "summary")
}

// addChatUsage adds the usage of one model call to a turn's usage.
func addChatUsage(u *runtime.Usage, c ChatUsage) {
	u.Add(runtime.Usage{InputTokens: c.InputTokens, OutputTokens: c.OutputTokens,
		CacheReadTokens: c.CacheReadTokens, CacheWriteTokens: c.CacheWriteTokens,
		CostUSD: c.CostUSD, CostKnown: c.CostKnown, CostSource: costSource(c)})
}

func costSource(c ChatUsage) string {
	if c.CostKnown {
		return "provider"
	}
	return ""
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
