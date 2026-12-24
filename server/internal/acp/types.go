package acp

import (
	"encoding/json"
	"strings"
)

// ProtocolVersion is the ACP major version this client speaks.
const ProtocolVersion = 1

// Meta is the free-form _meta object.
type Meta map[string]any

type Implementation struct {
	Name    string `json:"name"`
	Title   string `json:"title,omitempty"`
	Version string `json:"version,omitempty"`
}

type FileSystemCapabilities struct {
	ReadTextFile  bool `json:"readTextFile"`
	WriteTextFile bool `json:"writeTextFile"`
}

type AuthCapabilities struct {
	Terminal bool `json:"terminal"`
}

type ClientCapabilities struct {
	FS       FileSystemCapabilities `json:"fs"`
	Terminal bool                   `json:"terminal"`
	Auth     AuthCapabilities       `json:"auth"`
	// Subagents says that Acorn shows an agent's subagents as sessions of
	// their own (see subagent.go).
	Subagents *struct{} `json:"subagents,omitempty"`
	// Session says what the client understands about sessions: with
	// compaction the agent reports a compaction as compaction_update, not as
	// text or a made-up tool call.
	Session *ClientSessionCapabilities `json:"session,omitempty"`
	Meta    Meta                       `json:"_meta,omitempty"`
}

type ClientSessionCapabilities struct {
	Compaction *struct{} `json:"compaction,omitempty"`
}

type InitializeRequest struct {
	ProtocolVersion    int                `json:"protocolVersion"`
	ClientCapabilities ClientCapabilities `json:"clientCapabilities"`
	ClientInfo         *Implementation    `json:"clientInfo,omitempty"`
}

type PromptCapabilities struct {
	Image           bool `json:"image"`
	Audio           bool `json:"audio"`
	EmbeddedContext bool `json:"embeddedContext"`
}

type MCPCapabilities struct {
	HTTP bool `json:"http"`
	SSE  bool `json:"sse"`
}

// SessionCapabilities lists optional session features. Each present
// (non-null) key means "supported".
type SessionCapabilities struct {
	SystemPrompt *struct {
		Mode *struct {
			Override json.RawMessage `json:"override,omitempty"`
		} `json:"mode,omitempty"`
	} `json:"systemPrompt,omitempty"`
	Close  json.RawMessage `json:"close,omitempty"`
	Resume json.RawMessage `json:"resume,omitempty"`
	List   json.RawMessage `json:"list,omitempty"`
}

type AgentAuthCapabilities struct {
	Status json.RawMessage `json:"status,omitempty"`
	Logout json.RawMessage `json:"logout,omitempty"`
}

type AgentCapabilities struct {
	LoadSession         bool                  `json:"loadSession"`
	PromptCapabilities  PromptCapabilities    `json:"promptCapabilities"`
	MCPCapabilities     MCPCapabilities       `json:"mcpCapabilities"`
	SessionCapabilities SessionCapabilities   `json:"sessionCapabilities"`
	Auth                AgentAuthCapabilities `json:"auth"`
	Meta                Meta                  `json:"_meta,omitempty"`
}

// AuthMethod is an "agent" auth method (call authenticate) or a "terminal"
// one (run the agent binary with Args/Env in a terminal for the user).
type AuthMethod struct {
	ID          string            `json:"id"`
	Name        string            `json:"name"`
	Description string            `json:"description,omitempty"`
	Type        string            `json:"type,omitempty"` // "" (agent) | "terminal"
	Args        []string          `json:"args,omitempty"`
	Env         map[string]string `json:"env,omitempty"`
	Meta        Meta              `json:"_meta,omitempty"`
}

// IsTerminal reports whether the method is a terminal sign-in. Older agents
// advertise it via _meta["terminal-auth"].
func (m AuthMethod) IsTerminal() bool {
	if m.Type == "terminal" {
		return true
	}
	_, ok := m.Meta["terminal-auth"]
	return ok
}

// TerminalCommand returns the args/env of a terminal sign-in. For the legacy
// _meta["terminal-auth"] form it also returns a command override.
func (m AuthMethod) TerminalCommand() (command string, args []string, env map[string]string) {
	if m.Type == "terminal" {
		return "", m.Args, m.Env
	}
	if raw, ok := m.Meta["terminal-auth"].(map[string]any); ok {
		if c, ok := raw["command"].(string); ok {
			command = c
		}
		if a, ok := raw["args"].([]any); ok {
			for _, x := range a {
				if s, ok := x.(string); ok {
					args = append(args, s)
				}
			}
		}
		if e, ok := raw["env"].(map[string]any); ok {
			env = map[string]string{}
			for k, v := range e {
				if s, ok := v.(string); ok {
					env[k] = s
				}
			}
		}
	}
	return command, args, env
}

type InitializeResponse struct {
	ProtocolVersion   int               `json:"protocolVersion"`
	AgentCapabilities AgentCapabilities `json:"agentCapabilities"`
	AuthMethods       []AuthMethod      `json:"authMethods"`
	AgentInfo         *Implementation   `json:"agentInfo,omitempty"`
	// Meta holds extensions; claude-agent-acp and codex-acp advertise
	// steering here as {"steering": {"supported": true}}.
	Meta Meta `json:"_meta,omitempty"`
}

// SupportsSteering reports whether the agent takes _session/steering.
func (r InitializeResponse) SupportsSteering() bool {
	st, ok := r.Meta["steering"].(map[string]any)
	if !ok {
		return false
	}
	v, _ := st["supported"].(bool)
	return v
}

// SteerMethod is the ACP extension request that hands a message to the
// running turn (claude-agent-acp, codex-acp).
const SteerMethod = "_session/steering"

// SteerRequest asks the agent to inject prompt into the running turn. With
// idleBehavior "promptRequired" an agent with no running turn answers
// {"outcome":"promptRequired"} and starts nothing; the client then sends a
// normal session/prompt.
type SteerRequest struct {
	SessionID string         `json:"sessionId"`
	Prompt    []ContentBlock `json:"prompt"`
	Meta      Meta           `json:"_meta,omitempty"`
}

// SteerResponse: outcome is "injected", "promptRequired", "startedNewTurn"
// or "failed".
type SteerResponse struct {
	Outcome string `json:"outcome"`
	Reason  string `json:"reason,omitempty"`
}

type AuthenticateRequest struct {
	MethodID string `json:"methodId"`
}

type AuthStatusResponse struct {
	State string `json:"state"` // authenticated|unauthenticated|not_required|unknown
}

type EnvVariable struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type HTTPHeader struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// MCPServer is the wire form: http ({type:"http", name, url, headers}) or
// stdio ({name, command, args, env}).
type MCPServer struct {
	Type    string        `json:"type,omitempty"`
	Name    string        `json:"name"`
	URL     string        `json:"url,omitempty"`
	Headers []HTTPHeader  `json:"headers,omitempty"`
	Command string        `json:"command,omitempty"`
	Args    []string      `json:"args,omitempty"`
	Env     []EnvVariable `json:"env,omitempty"`
}

// MarshalJSON emits the fields required by the variant.
func (s MCPServer) MarshalJSON() ([]byte, error) {
	if s.Type == "http" || s.Type == "sse" {
		h := s.Headers
		if h == nil {
			h = []HTTPHeader{}
		}
		return json.Marshal(struct {
			Type    string       `json:"type"`
			Name    string       `json:"name"`
			URL     string       `json:"url"`
			Headers []HTTPHeader `json:"headers"`
		}{s.Type, s.Name, s.URL, h})
	}
	args, env := s.Args, s.Env
	if args == nil {
		args = []string{}
	}
	if env == nil {
		env = []EnvVariable{}
	}
	return json.Marshal(struct {
		Name    string        `json:"name"`
		Command string        `json:"command"`
		Args    []string      `json:"args"`
		Env     []EnvVariable `json:"env"`
	}{s.Name, s.Command, args, env})
}

type SystemPrompt struct {
	Mode    string         `json:"mode"`
	Content []ContentBlock `json:"content"`
}

type NewSessionRequest struct {
	Cwd          string        `json:"cwd"`
	MCPServers   []MCPServer   `json:"mcpServers"`
	SystemPrompt *SystemPrompt `json:"systemPrompt,omitempty"`
	Meta         Meta          `json:"_meta,omitempty"`
}

type LoadSessionRequest struct {
	SessionID    string        `json:"sessionId"`
	Cwd          string        `json:"cwd"`
	MCPServers   []MCPServer   `json:"mcpServers"`
	SystemPrompt *SystemPrompt `json:"systemPrompt,omitempty"`
	Meta         Meta          `json:"_meta,omitempty"`
}

type SessionMode struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

type SessionModeState struct {
	CurrentModeID  string        `json:"currentModeId"`
	AvailableModes []SessionMode `json:"availableModes"`
}

// ModelInfoWire is one model in the (pre-config-option) "models" state that
// some agents still return.
type ModelInfoWire struct {
	ModelID     string `json:"modelId"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

type SessionModelState struct {
	CurrentModelID  string          `json:"currentModelId"`
	AvailableModels []ModelInfoWire `json:"availableModels"`
}

// ConfigSelectOption is one value of a select config option.
type ConfigSelectOption struct {
	Value       string `json:"value"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

// ConfigOption is a session config option (select or boolean).
type ConfigOption struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Category    string `json:"category,omitempty"` // mode|model|model_config|speed|thought_level|...
	Type        string `json:"type"`               // select|boolean
	// CurrentValue is a string for select and a bool for boolean.
	CurrentValue json.RawMessage `json:"currentValue"`
	// Options is the flattened list of select values (groups are flattened
	// on decode).
	Options []ConfigSelectOption `json:"-"`
	RawOpts json.RawMessage      `json:"options,omitempty"`
}

// UnmarshalJSON flattens grouped select options.
func (o *ConfigOption) UnmarshalJSON(b []byte) error {
	type alias ConfigOption
	var a alias
	if err := json.Unmarshal(b, &a); err != nil {
		return err
	}
	*o = ConfigOption(a)
	o.Options = nil
	if len(o.RawOpts) > 0 {
		var items []json.RawMessage
		if json.Unmarshal(o.RawOpts, &items) == nil {
			for _, it := range items {
				var probe struct {
					Group   string               `json:"group"`
					Options []ConfigSelectOption `json:"options"`
					ConfigSelectOption
				}
				if json.Unmarshal(it, &probe) != nil {
					continue
				}
				if probe.Group != "" {
					o.Options = append(o.Options, probe.Options...)
				} else if probe.Value != "" {
					o.Options = append(o.Options, probe.ConfigSelectOption)
				}
			}
		}
	}
	return nil
}

// Current returns the current value as a string ("true"/"false" for booleans).
func (o ConfigOption) Current() string {
	var s string
	if json.Unmarshal(o.CurrentValue, &s) == nil {
		return s
	}
	var b bool
	if json.Unmarshal(o.CurrentValue, &b) == nil {
		if b {
			return "true"
		}
		return "false"
	}
	return strings.Trim(string(o.CurrentValue), `"`)
}

type NewSessionResponse struct {
	SessionID     string             `json:"sessionId"`
	Modes         *SessionModeState  `json:"modes,omitempty"`
	Models        *SessionModelState `json:"models,omitempty"`
	ConfigOptions []ConfigOption     `json:"configOptions,omitempty"`
}

type LoadSessionResponse struct {
	Modes         *SessionModeState  `json:"modes,omitempty"`
	Models        *SessionModelState `json:"models,omitempty"`
	ConfigOptions []ConfigOption     `json:"configOptions,omitempty"`
}

// ContentBlock is a prompt or message content block.
type ContentBlock struct {
	Type     string          `json:"type"`
	Text     string          `json:"text,omitempty"`
	Data     string          `json:"data,omitempty"`
	MimeType string          `json:"mimeType,omitempty"`
	URI      string          `json:"uri,omitempty"`
	Name     string          `json:"name,omitempty"`
	Resource json.RawMessage `json:"resource,omitempty"`
}

// MarshalJSON keeps required fields present for each variant.
func (c ContentBlock) MarshalJSON() ([]byte, error) {
	switch c.Type {
	case "text":
		return json.Marshal(struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}{c.Type, c.Text})
	case "image", "audio":
		return json.Marshal(struct {
			Type     string `json:"type"`
			Data     string `json:"data"`
			MimeType string `json:"mimeType"`
			URI      string `json:"uri,omitempty"`
		}{c.Type, c.Data, c.MimeType, c.URI})
	case "resource_link":
		return json.Marshal(struct {
			Type     string `json:"type"`
			URI      string `json:"uri"`
			Name     string `json:"name"`
			MimeType string `json:"mimeType,omitempty"`
		}{c.Type, c.URI, c.Name, c.MimeType})
	}
	type alias ContentBlock
	return json.Marshal(alias(c))
}

type PromptRequest struct {
	SessionID string         `json:"sessionId"`
	Prompt    []ContentBlock `json:"prompt"`
}

type PromptUsage struct {
	InputTokens       int `json:"inputTokens"`
	OutputTokens      int `json:"outputTokens"`
	TotalTokens       int `json:"totalTokens"`
	ThoughtTokens     int `json:"thoughtTokens,omitempty"`
	CachedReadTokens  int `json:"cachedReadTokens,omitempty"`
	CachedWriteTokens int `json:"cachedWriteTokens,omitempty"`
}

type PromptResponse struct {
	StopReason string       `json:"stopReason"`
	Usage      *PromptUsage `json:"usage,omitempty"`
	Meta       Meta         `json:"_meta,omitempty"`
}

type CancelNotification struct {
	SessionID string `json:"sessionId"`
}

type SetModeRequest struct {
	SessionID string `json:"sessionId"`
	ModeID    string `json:"modeId"`
}

type SetModelRequest struct {
	SessionID string `json:"sessionId"`
	ModelID   string `json:"modelId"`
}

type SetConfigOptionRequest struct {
	SessionID string `json:"sessionId"`
	ConfigID  string `json:"configId"`
	Type      string `json:"type,omitempty"` // "boolean" for boolean options
	Value     any    `json:"value"`
}

type SetConfigOptionResponse struct {
	ConfigOptions []ConfigOption `json:"configOptions"`
}

// SessionNotification is the params of session/update.
type SessionNotification struct {
	SessionID string          `json:"sessionId"`
	Update    json.RawMessage `json:"update"`
}

// ToolCallLocation is a file location touched by a tool call.
type ToolCallLocation struct {
	Path string `json:"path"`
	Line *int   `json:"line,omitempty"`
}

// ToolCallContent is content produced by a tool call.
type ToolCallContent struct {
	Type       string        `json:"type"` // content|diff|terminal
	Content    *ContentBlock `json:"content,omitempty"`
	Path       string        `json:"path,omitempty"`
	OldText    *string       `json:"oldText,omitempty"`
	NewText    string        `json:"newText,omitempty"`
	TerminalID string        `json:"terminalId,omitempty"`
}

// ToolCallFields is the union of tool_call and tool_call_update fields.
type ToolCallFields struct {
	ToolCallID string             `json:"toolCallId"`
	Title      *string            `json:"title,omitempty"`
	Name       *string            `json:"name,omitempty"`
	Kind       *string            `json:"kind,omitempty"`
	Status     *string            `json:"status,omitempty"`
	Content    []ToolCallContent  `json:"content,omitempty"`
	Locations  []ToolCallLocation `json:"locations,omitempty"`
	RawInput   json.RawMessage    `json:"rawInput,omitempty"`
	RawOutput  json.RawMessage    `json:"rawOutput,omitempty"`
	Meta       Meta               `json:"_meta,omitempty"`
}

// Session update payloads, decoded per "sessionUpdate" kind.

type updateKind struct {
	Kind string `json:"sessionUpdate"`
}

type ContentChunk struct {
	Content ContentBlock `json:"content"`
}

type PlanUpdateWire struct {
	Entries []PlanEntryWire `json:"entries"`
}

type PlanUpdateV2 struct {
	Plan struct {
		Type    string          `json:"type"` // items|markdown
		Entries []PlanEntryWire `json:"entries"`
		Content string          `json:"content"`
	} `json:"plan"`
}

type AvailableCommandsUpdate struct {
	AvailableCommands []AvailableCommand `json:"availableCommands"`
}

type CurrentModeUpdate struct {
	CurrentModeID string `json:"currentModeId"`
}

type ConfigOptionUpdate struct {
	ConfigOptions []ConfigOption `json:"configOptions"`
}

type UsageUpdate struct {
	Used int `json:"used"`
	Size int `json:"size"`
	// Cost is the session's cost so far (a running total), when the agent
	// knows it.
	Cost *struct {
		Amount   float64 `json:"amount"`
		Currency string  `json:"currency"`
	} `json:"cost,omitempty"`
	Meta Meta `json:"_meta,omitempty"`
}

type NoticeUpdate struct {
	Severity string `json:"severity"`
	Title    string `json:"title"`
}

type CompactionUpdate struct {
	Status  string          `json:"status"` // in_progress | completed | failed | cancelled
	Error   string          `json:"error"`
	Summary json.RawMessage `json:"summary"`
}

type PlanEntryWire struct {
	Content  string `json:"content"`
	Priority string `json:"priority"`
	Status   string `json:"status"`
}

type AvailableCommand struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	// Input is set when the command takes text after its name.
	Input *struct {
		Hint string `json:"hint"`
	} `json:"input,omitempty"`
}

// Permission requests.

type PermissionOption struct {
	OptionID string `json:"optionId"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
}

type RequestPermissionRequest struct {
	SessionID string             `json:"sessionId"`
	ToolCall  ToolCallFields     `json:"toolCall"`
	Options   []PermissionOption `json:"options"`
}

type PermissionOutcome struct {
	Outcome  string `json:"outcome"` // cancelled|selected
	OptionID string `json:"optionId,omitempty"`
}

type RequestPermissionResponse struct {
	Outcome PermissionOutcome `json:"outcome"`
}

// File system.

type ReadTextFileRequest struct {
	SessionID string `json:"sessionId"`
	Path      string `json:"path"`
	Line      *int   `json:"line,omitempty"`
	Limit     *int   `json:"limit,omitempty"`
}

type ReadTextFileResponse struct {
	Content string `json:"content"`
}

type WriteTextFileRequest struct {
	SessionID string `json:"sessionId"`
	Path      string `json:"path"`
	Content   string `json:"content"`
}

// Terminals.

type CreateTerminalRequest struct {
	SessionID       string        `json:"sessionId"`
	Command         string        `json:"command"`
	Args            []string      `json:"args,omitempty"`
	Env             []EnvVariable `json:"env,omitempty"`
	Cwd             *string       `json:"cwd,omitempty"`
	OutputByteLimit *int64        `json:"outputByteLimit,omitempty"`
}

type CreateTerminalResponse struct {
	TerminalID string `json:"terminalId"`
}

type TerminalRequest struct {
	SessionID  string `json:"sessionId"`
	TerminalID string `json:"terminalId"`
}

type TerminalExitStatus struct {
	ExitCode *int    `json:"exitCode"`
	Signal   *string `json:"signal"`
}

type TerminalOutputResponse struct {
	Output     string              `json:"output"`
	Truncated  bool                `json:"truncated"`
	ExitStatus *TerminalExitStatus `json:"exitStatus,omitempty"`
}
