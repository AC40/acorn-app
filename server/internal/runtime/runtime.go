package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"
)

var ErrUnsupported = errors.New("runtime: operation not supported")

type BrainKind string

const (
	BrainACP BrainKind = "acp"
	BrainAPI BrainKind = "api"
)

type Brain struct {
	Kind     BrainKind         `json:"kind"`
	AgentID  string            `json:"agentId,omitempty"`
	Provider string            `json:"provider,omitempty"`
	Model    string            `json:"model,omitempty"`
	Options  map[string]string `json:"options,omitempty"`
}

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

func (b Brain) SameHarness(o Brain) bool {
	return b.Kind == o.Kind && b.AgentID == o.AgentID && b.Provider == o.Provider
}

type MCPServer struct {
	Name    string            `json:"name"`
	URL     string            `json:"url,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
	Command string            `json:"command,omitempty"`
	Args    []string          `json:"args,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
	Tools   []string          `json:"-"`
	Loaded  []string          `json:"-"`
}

type SessionConfig struct {
	BotID        string
	BotHandle    string
	Brain        Brain
	WorkDir      string
	Env          map[string]string
	SystemPrompt string
	MCPServers   []MCPServer
	SharedDir    string
	ReadOnlyDirs []string
	ResumeID     string
	CostSoFar    float64
	Bare         bool
	Wrap         WrapFunc
	Limited      bool
	WebClient    func(base *http.Client) *http.Client
}

type WrapFunc func(path string, args []string) (string, []string)

func (w WrapFunc) Apply(path string, args []string) (string, []string) {
	if w == nil {
		return path, args
	}
	return w(path, args)
}

type UserError interface {
	error
	UserCode() string
	UserMessage() string
	UserHint() string
}

type Problem struct {
	Code    string
	Message string
	Hint    string
	Status  int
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

type Handoff struct {
	Summary   string
	Recent    []HandoffTurn
	Missing   bool
	Shortened bool
}

const OlderMissing = "Some older messages of this chat are not shown here. search_history finds them."

type HandoffTurn struct {
	Role   string
	Author string
	Text   string
}

type ContentBlock struct {
	Type     string `json:"type"`
	Text     string `json:"text,omitempty"`
	MimeType string `json:"mimeType,omitempty"`
	Data     string `json:"data,omitempty"`
	URI      string `json:"uri,omitempty"`
	Name     string `json:"name,omitempty"`
}

type PromptRequest struct {
	Content []ContentBlock
	Handoff *Handoff
}

type Event interface{ isEvent() }

type TextDelta struct {
	Channel string
	Text    string
}

type ToolCall struct {
	ID         string
	Title      string
	Kind       string
	Status     string
	Input      json.RawMessage
	Output     string
	Server     string
	Tool       string
	Locations  []Location
	Diff       *Diff
	WholeAgent *Subagent
}

type Subagent struct {
	ID        string         `json:"id"`
	Name      string         `json:"name"`
	Type      string         `json:"type,omitempty"`
	State     string         `json:"state"`
	Parent    string         `json:"parent,omitempty"`
	Prompt    string         `json:"prompt,omitempty"`
	Result    string         `json:"result,omitempty"`
	Steps     []SubagentStep `json:"steps"`
	StepCount int            `json:"stepCount"`
}

type SubagentCall struct{ Call ToolCall }

type SubagentStep struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Kind   string `json:"kind"`
	Status string `json:"status"`
}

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

type Plan struct{ Entries []PlanEntry }

type PlanEntry struct {
	Content  string `json:"content"`
	Status   string `json:"status"`
	Priority string `json:"priority,omitempty"`
}

type Usage struct {
	InputTokensWithCache, OutputTokens, ContextTokens, ContextWindow int
	CacheReadTokens, CacheWriteTokens                                int
	CostUSD                                                          float64
	CostKnown                                                        bool
	CostSource                                                       CostSource
	SessionCostUSD                                                   float64
	Model                                                            string
	Source                                                           UseSource
}

type CostSource string

const (
	CostByProvider CostSource = "provider"
	CostEstimated  CostSource = "estimate"
	CostByAgent    CostSource = "agent"
)

type UseSource string

const (
	UseTurn    UseSource = "turn"
	UseReview  UseSource = "review"
	UseSummary UseSource = "summary"
	UseCall    UseSource = "call"
	UseMeeting UseSource = "meeting"
	UseImport  UseSource = "import"
	UseAvatar  UseSource = "avatar"
)

func (u *Usage) Add(o Usage) {
	u.InputTokensWithCache += o.InputTokensWithCache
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

type Context struct{ Tokens, Window int }

type Compaction struct {
	Status  string
	Summary string
	Error   string
}

type Notice struct {
	Level string
	Text  string
}

type Command struct {
	Name        string  `json:"name"`
	Description string  `json:"description"`
	Hint        *string `json:"hint"`
}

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

type PermissionRequest struct {
	ToolCall ToolCall
	Subagent string
	Options  []PermissionOption
}

type PermissionOption struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Kind string `json:"kind"`
}

type PermissionDecision struct {
	OptionID  string
	Cancelled bool
	Note      string
	FromAcorn bool
}

type DenialNoter interface {
	DeliversDenialNotes()
}

type Compactor interface {
	Compact(ctx context.Context) (summary string, err error)
}

type ConversationSizer interface {
	ConversationTokens() int
}

var ErrNothingToCompact = errors.New("runtime: nothing to compact")

const (
	CauseLimit = "limit"
	CauseKey   = "key"
	CauseModel = "model"
	CauseDown  = "down"

	CauseSignedOut = "signed_out"
)

type CauseError interface {
	error
	Cause() (cause string, resetsAt time.Time)
}

var ErrNoTurn = errors.New("runtime: no turn is running")

type Steerer interface {
	CanSteer() bool
	Steer(ctx context.Context, content []ContentBlock) error
}

var ErrNotRunning = errors.New("runtime: this does not run any more")

type WorkStopper interface {
	CanStop(ToolCall) bool
	StopWork(ctx context.Context, toolCallID string) error
}

type Host interface {
	Emit(Event)
	RequestPermission(ctx context.Context, req PermissionRequest) PermissionDecision
}

const (
	StopEndTurn         = "end_turn"
	StopMaxTokens       = "max_tokens"
	StopMaxTurnRequests = "max_turn_requests"
	StopRefusal         = "refusal"
	StopCancelled       = "cancelled"
)

type TurnResult struct {
	StopReason string
	FinalText  string
}

type Runtime interface {
	Open(ctx context.Context, cfg SessionConfig, host Host) (sessionID string, resumed bool, err error)
	Prompt(ctx context.Context, req PromptRequest) (TurnResult, error)
	Cancel(ctx context.Context) error
	SetModel(ctx context.Context, model string, options map[string]string) error
	Summarize(ctx context.Context, instructions string) (string, error)
	Close() error
}

type Factory interface {
	Supports(b Brain) bool
	New(b Brain) (Runtime, error)
}
