package acp

import (
	"encoding/json"
	"strings"
)

const ProtocolVersion = 1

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
	FS        FileSystemCapabilities     `json:"fs"`
	Terminal  bool                       `json:"terminal"`
	Auth      AuthCapabilities           `json:"auth"`
	Subagents *struct{}                  `json:"subagents,omitempty"`
	Session   *ClientSessionCapabilities `json:"session,omitempty"`
	Meta      Meta                       `json:"_meta,omitempty"`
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
	Image bool `json:"image"`
}

type MCPCapabilities struct {
	HTTP bool `json:"http"`
}

type SessionCapabilities struct {
	SystemPrompt *struct {
		Mode *struct {
			Override json.RawMessage `json:"override,omitempty"`
		} `json:"mode,omitempty"`
	} `json:"systemPrompt,omitempty"`
	Close json.RawMessage `json:"close,omitempty"`
}

func supported(key json.RawMessage) bool { return len(key) > 0 && string(key) != "null" }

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
}

type AuthMethod struct {
	ID          string            `json:"id"`
	Name        string            `json:"name"`
	Description string            `json:"description,omitempty"`
	Type        string            `json:"type,omitempty"`
	Args        []string          `json:"args,omitempty"`
	Env         map[string]string `json:"env,omitempty"`
	Meta        Meta              `json:"_meta,omitempty"`
}

func (m AuthMethod) IsTerminal() bool {
	if m.Type == "terminal" {
		return true
	}
	_, ok := m.Meta["terminal-auth"]
	return ok
}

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
	Meta              Meta              `json:"_meta,omitempty"`
}

func (r InitializeResponse) SupportsSteering() bool {
	st, ok := r.Meta["steering"].(map[string]any)
	if !ok {
		return false
	}
	v, _ := st["supported"].(bool)
	return v
}

const SteerMethod = "_session/steering"

type SteerRequest struct {
	SessionID string         `json:"sessionId"`
	Prompt    []ContentBlock `json:"prompt"`
	Meta      Meta           `json:"_meta,omitempty"`
}

type SteerResponse struct {
	Outcome string `json:"outcome"`
}

type AuthenticateRequest struct {
	MethodID string `json:"methodId"`
}

type AuthStatusResponse struct {
	State string `json:"state"`
}

type EnvVariable struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type HTTPHeader struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type MCPServer struct {
	Type    string        `json:"type,omitempty"`
	Name    string        `json:"name"`
	URL     string        `json:"url,omitempty"`
	Headers []HTTPHeader  `json:"headers,omitempty"`
	Command string        `json:"command,omitempty"`
	Args    []string      `json:"args,omitempty"`
	Env     []EnvVariable `json:"env,omitempty"`
}

func (s MCPServer) MarshalJSON() ([]byte, error) {
	if s.Type == "http" {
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
	SessionID string `json:"sessionId"`
	NewSessionRequest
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

type ModelInfoWire struct {
	ModelID     string `json:"modelId"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

type SessionModelState struct {
	CurrentModelID  string          `json:"currentModelId"`
	AvailableModels []ModelInfoWire `json:"availableModels"`
}

type ConfigSelectOption struct {
	Value       string `json:"value"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

type ConfigOption struct {
	ID           string               `json:"id"`
	Name         string               `json:"name"`
	Description  string               `json:"description,omitempty"`
	Category     string               `json:"category,omitempty"`
	Type         string               `json:"type"`
	CurrentValue json.RawMessage      `json:"currentValue"`
	Options      []ConfigSelectOption `json:"-"`
	RawOpts      json.RawMessage      `json:"options,omitempty"`
}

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

type SessionResponse struct {
	SessionID     string             `json:"sessionId"`
	Modes         *SessionModeState  `json:"modes,omitempty"`
	Models        *SessionModelState `json:"models,omitempty"`
	ConfigOptions []ConfigOption     `json:"configOptions,omitempty"`
}

type ContentBlock struct {
	Type     string `json:"type"`
	Text     string `json:"text,omitempty"`
	Data     string `json:"data,omitempty"`
	MimeType string `json:"mimeType,omitempty"`
	URI      string `json:"uri,omitempty"`
	Name     string `json:"name,omitempty"`
}

func (c ContentBlock) MarshalJSON() ([]byte, error) {
	switch c.Type {
	case "text":
		return json.Marshal(struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}{c.Type, c.Text})
	case "image":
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
	CachedReadTokens  int `json:"cachedReadTokens,omitempty"`
	CachedWriteTokens int `json:"cachedWriteTokens,omitempty"`
}

type PromptResponse struct {
	StopReason string       `json:"stopReason"`
	Usage      *PromptUsage `json:"usage,omitempty"`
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
	Type      string `json:"type,omitempty"`
	Value     any    `json:"value"`
}

type SetConfigOptionResponse struct {
	ConfigOptions []ConfigOption `json:"configOptions"`
}

type SessionNotification struct {
	SessionID string          `json:"sessionId"`
	Update    json.RawMessage `json:"update"`
}

type ToolCallLocation struct {
	Path string `json:"path"`
	Line *int   `json:"line,omitempty"`
}

type ToolCallContent struct {
	Type       string        `json:"type"`
	Content    *ContentBlock `json:"content,omitempty"`
	Path       string        `json:"path,omitempty"`
	OldText    *string       `json:"oldText,omitempty"`
	NewText    string        `json:"newText,omitempty"`
	TerminalID string        `json:"terminalId,omitempty"`
}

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
		Type    string          `json:"type"`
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
	ID      string          `json:"compactionId"`
	Status  string          `json:"status"`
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
	Input       *struct {
		Hint string `json:"hint"`
	} `json:"input,omitempty"`
}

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
	Outcome  string `json:"outcome"`
	OptionID string `json:"optionId,omitempty"`
}

type RequestPermissionResponse struct {
	Outcome PermissionOutcome `json:"outcome"`
}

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
