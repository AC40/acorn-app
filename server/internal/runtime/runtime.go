// Package runtime defines the contract between the Acorn engine and the
// brains that run a bot (ACP agents and the native API loop).
//
// The engine owns the thread. A Runtime is a disposable cache of it: when a
// runtime has no session that already holds the thread, the engine passes a
// Handoff with the context to carry over.
package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"
)

// ErrUnsupported is returned by optional operations a runtime cannot do.
var ErrUnsupported = errors.New("runtime: operation not supported")

// BrainKind says what sort of program a brain is.
type BrainKind string

const (
	BrainACP BrainKind = "acp" // an agent program that speaks ACP
	BrainAPI BrainKind = "api" // Acorn's own loop on the API of a provider
)

// Brain selects what runs a bot. It mirrors the protocol type Brain.
type Brain struct {
	Kind     BrainKind         `json:"kind"`
	AgentID  string            `json:"agentId,omitempty"`  // ACP agent id, e.g. "claude-acp"
	Provider string            `json:"provider,omitempty"` // API provider id, e.g. "anthropic"
	Model    string            `json:"model,omitempty"`
	Options  map[string]string `json:"options,omitempty"` // e.g. {"effort":"high"}
}

// Check says what is wrong with a brain that somebody chose. A brain names an
// agent or a provider, never both: the two together are the key of its session
// and of its limits, so a stray one would make a second brain of the same.
func (b Brain) Check() error {
	switch b.Kind {
	case BrainACP:
		if b.AgentID == "" {
			return errors.New("an ACP brain needs an agentId")
		}
		if b.Provider != "" {
			return errors.New("an ACP brain has no provider")
		}
	case BrainAPI:
		if b.Provider == "" {
			return errors.New("an API brain needs a provider")
		}
		if b.AgentID != "" {
			return errors.New("an API brain has no agentId")
		}
	default:
		return errors.New("brain kind must be acp or api")
	}
	return nil
}

// SameHarness reports whether b and o run on the same agent/provider, so a
// model change can happen inside the live session.
func (b Brain) SameHarness(o Brain) bool {
	return b.Kind == o.Kind && b.AgentID == o.AgentID && b.Provider == o.Provider
}

// MCPServer is an MCP server the runtime must attach to the session.
// Acorn always passes its own server ("acorn") plus the gateway endpoints of
// the bot's connections. Exactly one of URL or Command is set.
type MCPServer struct {
	Name    string            `json:"name"`
	URL     string            `json:"url,omitempty"`     // Streamable HTTP endpoint
	Headers map[string]string `json:"headers,omitempty"` // e.g. Authorization
	Command string            `json:"command,omitempty"` // stdio fallback (acorn mcp-bridge)
	Args    []string          `json:"args,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
}

// SessionConfig is everything a runtime needs to open a session for a bot.
type SessionConfig struct {
	BotID        string
	BotHandle    string
	Brain        Brain
	WorkDir      string            // bot home folder; agent cwd
	Env          map[string]string // extra env for agent processes (HOME, PATH, tokens)
	SystemPrompt string            // Acorn instructions + memory + tool guide
	MCPServers   []MCPServer
	// SharedDir is the folder all bots may read and write ("" = none). The bot
	// reaches it by the link "shared" in its home.
	SharedDir string
	// ReadOnlyDirs are folders besides WorkDir the bot may read but not
	// write (the skill library). Runtimes that check file access themselves
	// allow reads there.
	ReadOnlyDirs []string
	// ResumeID is a runtime-specific session id from a previous run of the
	// same harness (ACP session/load). Empty means new session.
	ResumeID string
	// CostSoFar is what the resumed session had cost before (USD), so that
	// only what comes after it counts as new.
	CostSoFar float64
	// Bare opens a session that only answers: SystemPrompt replaces the
	// agent's own, and there are no tools, as far as the agent lets us.
	Bare bool
	// Lean is a session without the agent's own tools and system prompt; the
	// MCP servers stay. For short runs that need nothing else.
	Lean bool
	// Wrap, when set, turns a command line into one that runs inside the
	// bot's sandbox (bubblewrap). Runtimes apply it to every process they
	// start for the bot: the agent itself, terminals, shell tools and stdio
	// MCP servers. Nil means no sandbox.
	Wrap WrapFunc
	// Limited: the user limited the bot's internet. The sandbox and WebClient
	// hold it; an agent also turns off what its maker's servers would open.
	Limited bool
	// WebClient, when set, turns the client of a runtime into one that keeps
	// to the websites of the bot.
	WebClient func(base *http.Client) *http.Client
}

// WrapFunc rewrites a command (path and args) to run in a sandbox.
type WrapFunc func(path string, args []string) (string, []string)

// Apply runs w on a command line; a nil WrapFunc returns it unchanged.
func (w WrapFunc) Apply(path string, args []string) (string, []string) {
	if w == nil {
		return path, args
	}
	return w(path, args)
}

// UserError is an error with texts written for people. Runtimes and
// factories return it for problems the user can fix (an agent that is not
// signed in, a rejected API key); the engine shows them in the thread.
type UserError interface {
	error
	UserCode() string
	UserMessage() string
	UserHint() string
}

// Problem is the UserError of the services that manage agents and providers.
type Problem struct {
	Code    string
	Message string
	Hint    string
	// Status is the HTTP status of the answer; 0 is 400.
	Status int
}

func (e *Problem) Error() string {
	if e.Hint != "" {
		return e.Message + " " + e.Hint
	}
	return e.Message
}

func (e *Problem) UserCode() string    { return e.Code }
func (e *Problem) UserMessage() string { return e.Message }
func (e *Problem) UserHint() string    { return e.Hint }

// Handoff carries context from earlier parts of the thread into a new session.
type Handoff struct {
	Summary string        // latest compaction summary, may be empty
	Recent  []HandoffTurn // recent messages, oldest first
}

type HandoffTurn struct {
	Role   string // "user" | "assistant" | "bot" | "routine" | "system"
	Author string // display name
	Text   string
}

// ContentBlock is one part of a prompt.
type ContentBlock struct {
	Type     string `json:"type"` // "text" | "image" | "resource_link"
	Text     string `json:"text,omitempty"`
	MimeType string `json:"mimeType,omitempty"`
	Data     string `json:"data,omitempty"` // base64 for images
	URI      string `json:"uri,omitempty"`
	Name     string `json:"name,omitempty"`
}

// PromptRequest is one turn.
type PromptRequest struct {
	Content []ContentBlock
	// Handoff is set when the session does not hold the thread yet.
	Handoff *Handoff
}

// Event is emitted while a turn runs. Concrete types: TextDelta, ToolCall,
// Plan, Usage, Notice. Commands may also come between turns.
type Event interface{ isEvent() }

// TextDelta streams assistant text ("message") or reasoning ("thought").
type TextDelta struct {
	Channel string // "message" | "thought"
	Text    string
}

// ToolCall is a create-or-update of a tool call, keyed by ID. Fields that are
// zero mean "unchanged" on updates.
type ToolCall struct {
	ID        string
	Title     string
	Kind      string // read|edit|delete|move|search|execute|think|fetch|mcp|acorn|computer|other
	Status    string // pending|in_progress|completed|failed
	Input     json.RawMessage
	Output    string
	Server    string // MCP server name when known
	Tool      string // MCP tool name when known
	Locations []Location
	Diff      *Diff
	// Agent is set when the call is a subagent the brain runs by itself.
	// It is always the whole state, not a change.
	Agent *Subagent
}

// Subagent is a helper that an agent starts inside its own turn (Claude's
// Agent tool, Codex's spawned agents). Acorn does not start or steer it; it
// shows it and can stop it. Background tasks are something else: those are
// Acorn's own.
type Subagent struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Type is the agent's word for the kind of helper ("general-purpose").
	Type  string `json:"type,omitempty"`
	State string `json:"state"` // SubagentRunning …
	// Parent is the subagent that started this one ("" = the bot).
	Parent string `json:"parent,omitempty"`
	Prompt string `json:"prompt,omitempty"`
	Result string `json:"result,omitempty"`
	// Steps are its newest tool calls; StepCount counts all of them.
	Steps     []SubagentStep `json:"steps"`
	StepCount int            `json:"stepCount"`
}

// SubagentCall reports a tool call of a subagent as it is, beside the short
// SubagentStep that is shown: what a subagent reads, the bot has read. It may
// also come between turns, from a subagent that went on.
type SubagentCall struct{ Call ToolCall }

// SubagentStep is a tool call of a subagent.
type SubagentStep struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Kind   string `json:"kind"`
	Status string `json:"status"`
}

// States of a subagent. Detached: it still ran when the turn ended, and
// nothing tells how it ends.
const (
	SubagentRunning  = "running"
	SubagentDone     = "done"
	SubagentFailed   = "failed"
	SubagentStopped  = "stopped"
	SubagentDetached = "detached"
)

type Location struct {
	Path string `json:"path"`
	Line int    `json:"line,omitempty"`
}

type Diff struct {
	Path    string `json:"path"`
	OldText string `json:"oldText"`
	NewText string `json:"newText"`
}

// Plan replaces the current plan.
type Plan struct{ Entries []PlanEntry }

type PlanEntry struct {
	Content  string `json:"content"`
	Status   string `json:"status"`
	Priority string `json:"priority,omitempty"`
}

// Usage reports token use when known. InputTokens counts all input of the
// model calls, cache reads and writes included; CacheReadTokens and
// CacheWriteTokens are the parts of it that came from or went to the prompt
// cache. Runtimes emit it once at the end of a turn (several events add up).
type Usage struct {
	InputTokens, OutputTokens, ContextTokens, ContextWindow int
	CacheReadTokens, CacheWriteTokens                       int
	// CostUSD is the cost, valid when CostKnown.
	CostUSD    float64
	CostKnown  bool
	CostSource CostSource
	// SessionCostUSD is the running total of the session, when the agent
	// counts one (0 = it does not).
	SessionCostUSD float64
	// Model is the model the agent reports it used ("" = unknown).
	Model string
	// Source is what the model was asked for, "" for UseTurn.
	Source UseSource
}

// CostSource says where a cost comes from ("" = there is none). It is stored
// with each record of use.
type CostSource string

const (
	CostByProvider CostSource = "provider" // the API billed it, e.g. OpenRouter
	CostEstimated  CostSource = "estimate" // counted by Acorn at list prices
	// CostByAgent is what an agent on a subscription says its use would cost
	// at API prices, e.g. Claude Code. Nobody pays it, so no spending limit
	// counts it.
	CostByAgent CostSource = "agent"
)

// UseSource says what a model was used for.
type UseSource string

const (
	UseTurn    UseSource = "turn"
	UseReview  UseSource = "review"  // a safety check
	UseSummary UseSource = "summary" // a handoff summary outside a turn
	UseCall    UseSource = "call"    // a voice call
	UseMeeting UseSource = "meeting" // the notes of a meeting
	UseImport  UseSource = "import"  // reading memories from elsewhere
	UseAvatar  UseSource = "avatar"  // drawing a shape for an avatar
)

// Add adds o to u. Context fields take o's values when set.
func (u *Usage) Add(o Usage) {
	u.InputTokens += o.InputTokens
	u.OutputTokens += o.OutputTokens
	u.CacheReadTokens += o.CacheReadTokens
	u.CacheWriteTokens += o.CacheWriteTokens
	if o.ContextWindow > 0 {
		u.ContextTokens, u.ContextWindow = o.ContextTokens, o.ContextWindow
	}
	if o.CostKnown {
		u.CostUSD += o.CostUSD
		u.CostKnown = true
		if u.CostSource == "" {
			u.CostSource = o.CostSource
		}
	}
	if o.SessionCostUSD > 0 {
		u.SessionCostUSD = o.SessionCostUSD
	}
	if o.Model != "" {
		u.Model = o.Model
	}
}

// Context says how full the session is now. Window is 0 when the size of the
// model's context is not known for sure; Tokens is 0 when the size of the
// session is not known (any more).
type Context struct{ Tokens, Window int }

// Compaction says that the session is being compacted (Status "started")
// or how that ended ("completed", "failed"). Summary is what the earlier
// messages became, when the runtime knows it.
type Compaction struct {
	Status  string
	Summary string
	Error   string
}

// Notice is an informational message from the runtime (e.g. "compacting").
type Notice struct {
	Level string // info|warning|error
	Text  string
}

// Command is a slash command the agent offers (ACP available_commands).
type Command struct {
	Name        string  `json:"name"`
	Description string  `json:"description"`
	Hint        *string `json:"hint"` // what to type after the name, if the agent says
}

// Commands replaces the list of commands the session offers. Runtimes send
// it whenever the agent changes the list, also outside a turn.
type Commands struct{ List []Command }

func (TextDelta) isEvent()    {}
func (Commands) isEvent()     {}
func (Context) isEvent()      {}
func (Compaction) isEvent()   {}
func (ToolCall) isEvent()     {}
func (SubagentCall) isEvent() {}
func (Plan) isEvent()         {}
func (Usage) isEvent()        {}
func (Notice) isEvent()       {}

// PermissionRequest is raised by a runtime before a sensitive tool runs.
type PermissionRequest struct {
	ToolCall ToolCall
	// Subagent is the name of the subagent that asks ("" = the bot itself).
	// Its calls are steps of the subagent, not items of the thread.
	Subagent string
	Options  []PermissionOption
}

type PermissionOption struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Kind string `json:"kind"` // allow_once|allow_always|reject_once|reject_always
}

// PermissionDecision answers a PermissionRequest. OptionID is one of the
// request's options; Cancelled means the turn was cancelled. Note is what
// the user wrote with a denial ("move them instead"), "" when nothing.
type PermissionDecision struct {
	OptionID  string
	Cancelled bool
	// Note says why a call was denied. FromAcorn: the words are Acorn's and
	// not the user's.
	Note      string
	FromAcorn bool
}

// DenialNoter is implemented by runtimes that give the model the Note of a
// denial together with the failed tool call. For the others the engine sends
// the note as a follow-up prompt in the same turn.
type DenialNoter interface {
	DeliversDenialNotes()
}

// Compactor is implemented by runtimes that can compact the live session:
// it goes on with a summary in place of the earlier messages. Compact
// returns the summary when it is known, ErrUnsupported when this session
// cannot, and ErrNothingToCompact when there is too little in it.
type Compactor interface {
	Compact(ctx context.Context) (summary string, err error)
}

// ErrNothingToCompact: the session is too short to compact.
var ErrNothingToCompact = errors.New("runtime: nothing to compact")

// Causes a CauseError names.
const (
	CauseLimit = "limit"
	CauseKey   = "key"
	CauseModel = "model"
	CauseDown  = "down"
)

// CauseError is an error that knows why the brain could not work. resetsAt
// is when a limit starts again (zero = not known).
type CauseError interface {
	error
	Cause() (cause string, resetsAt time.Time)
}

// ErrNoTurn is returned by Steer when no turn runs (or the turn ended
// before the message could get in). The caller runs it as a turn of its own.
var ErrNoTurn = errors.New("runtime: no turn is running")

// Steerer is implemented by runtimes that can hand a message to the running
// turn without stopping it ("steering"). The model reads the message at its
// next step (after the tool calls in flight) and goes on in the same turn.
type Steerer interface {
	// CanSteer reports whether this session can take a message mid-turn
	// (an ACP agent must advertise it).
	CanSteer() bool
	// Steer gives content to the running turn. It returns ErrNoTurn when no
	// turn can take it any more; the content was then not delivered.
	Steer(ctx context.Context, content []ContentBlock) error
}

// ErrNotRunning is returned by StopWork when the work has ended already.
var ErrNotRunning = errors.New("runtime: this does not run any more")

// WorkStopper is implemented by runtimes that can stop one command or one
// subagent of the running turn while the turn goes on. The model is told
// that the user stopped it.
type WorkStopper interface {
	// CanStop reports whether a running call can be stopped by itself.
	CanStop(ToolCall) bool
	// StopWork stops the call with this id. It returns ErrNotRunning when
	// there is nothing left to stop and ErrUnsupported when it cannot.
	StopWork(ctx context.Context, toolCallID string) error
}

// Host is implemented by the engine and given to runtimes.
type Host interface {
	// Emit streams an event into the thread.
	Emit(Event)
	// RequestPermission blocks until the approval engine decides.
	RequestPermission(ctx context.Context, req PermissionRequest) PermissionDecision
}

// StopReason values follow ACP.
const (
	StopEndTurn         = "end_turn"
	StopMaxTokens       = "max_tokens"
	StopMaxTurnRequests = "max_turn_requests"
	StopRefusal         = "refusal"
	StopCancelled       = "cancelled"
)

// TurnResult ends a turn.
type TurnResult struct {
	StopReason string
	// FinalText is the assistant text of the turn (used for bot replies).
	FinalText string
}

// Runtime runs one bot session for one brain.
type Runtime interface {
	// Open starts or resumes the session. Returns the runtime session id to
	// store for ResumeID, and whether the resumed session already holds the
	// thread (true only for a successful resume).
	Open(ctx context.Context, cfg SessionConfig, host Host) (sessionID string, resumed bool, err error)
	// Prompt runs one turn and blocks until it ends.
	Prompt(ctx context.Context, req PromptRequest) (TurnResult, error)
	// Cancel stops the running turn, if any.
	Cancel(ctx context.Context) error
	// SetModel changes the model inside the session. options are all of its
	// options: one that is not in them has its default.
	// Returns ErrUnsupported if the runtime cannot.
	SetModel(ctx context.Context, model string, options map[string]string) error
	// Summarize asks the session for a handoff summary without adding it to
	// the visible thread. Returns ErrUnsupported if the runtime cannot.
	Summarize(ctx context.Context, instructions string) (string, error)
	// Close ends the session and frees processes.
	Close() error
}

// Factory builds runtimes for a brain. Implemented by the agents/native
// packages and registered with the engine.
type Factory interface {
	// Supports reports whether this factory can run the brain.
	Supports(b Brain) bool
	New(b Brain) (Runtime, error)
}
