package domain

import (
	"time"

	"acorn/internal/runtime"
)

type Brain = runtime.Brain

func HarnessKey(b Brain) string { return string(b.Kind) + ":" + b.AgentID + ":" + b.Provider }

type AgentInfo struct {
	ID               string       `json:"id"`
	Name             string       `json:"name"`
	Description      string       `json:"description"`
	Icon             *string      `json:"icon"`
	Version          string       `json:"version"`
	Installed        bool         `json:"installed"`
	Installing       bool         `json:"installing"`
	Auth             string       `json:"auth"`
	AuthMethods      []AuthMethod `json:"authMethods"`
	Ready            bool         `json:"ready"`
	Featured         bool         `json:"featured"`
	Models           []ModelInfo  `json:"models"`
	LastError        *string      `json:"lastError"`
	InstalledVersion string       `json:"installedVersion"`
	UpdateAvailable  bool         `json:"updateAvailable"`
	Updating         bool         `json:"updating"`
	UpdateError      *string      `json:"updateError"`
}

type AgentSettings struct {
	AutoUpdate bool `json:"autoUpdate"`
}

type AuthMethod struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

type ModelInfo struct {
	ID            string        `json:"id"`
	Name          string        `json:"name"`
	Description   *string       `json:"description"`
	ContextWindow *int          `json:"contextWindow"`
	Options       []ModelOption `json:"options"`
}

type ModelOption struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Values  []string `json:"values"`
	Default string   `json:"default"`
}

const (
	ProviderAnthropic           = "anthropic"
	ProviderOpenAI              = "openai"
	ProviderOpenRouter          = "openrouter"
	ProviderGoogle              = "google"
	ProviderOpenAICompatible    = "openai_compatible"
	ProviderAnthropicCompatible = "anthropic_compatible"
	ProviderElevenLabs          = "elevenlabs"
	ProviderVoiceServer         = "voice_server"
)

func OwnEndpoint(kind string) bool {
	return kind == ProviderOpenAICompatible || kind == ProviderAnthropicCompatible
}

const (
	PurposeBrain = "brain"
	PurposeVoice = "voice"
)

type ProviderInfo struct {
	ID         string      `json:"id"`
	Name       string      `json:"name"`
	Kind       string      `json:"kind"`
	Purpose    string      `json:"purpose"`
	Configured bool        `json:"configured"`
	BaseURL    *string     `json:"baseUrl"`
	KeyHint    *string     `json:"keyHint"`
	Models     []ModelInfo `json:"models"`
	LastError  *string     `json:"lastError"`

	TypedModels []string `json:"typedModels"`
	NoModelList bool     `json:"noModelList"`
}

func ProviderPurpose(kind string) string {
	if kind == ProviderElevenLabs || kind == ProviderVoiceServer {
		return PurposeVoice
	}
	return PurposeBrain
}

type ProviderInput struct {
	APIKey  *string `json:"apiKey,omitempty"`
	BaseURL *string `json:"baseUrl,omitempty"`
	Name    *string `json:"name,omitempty"`
	Enabled *bool   `json:"enabled,omitempty"`

	Kind   *string   `json:"kind,omitempty"`
	Models *[]string `json:"models,omitempty"`
}

type Provider struct {
	ID        string
	Name      string
	Kind      string
	BaseURL   string
	Models    []string
	KeySealed []byte
	KeyHint   string
	Enabled   bool
	CreatedAt time.Time
	UpdatedAt time.Time
}

type BrainsResponse struct {
	Agents    []AgentInfo     `json:"agents"`
	Providers []ProviderInfo  `json:"providers"`
	Favorites []FavoriteModel `json:"favorites"`
}

type FavoriteModel struct {
	Kind     runtime.BrainKind `json:"kind"`
	AgentID  string            `json:"agentId,omitempty"`
	Provider string            `json:"provider,omitempty"`
	Model    string            `json:"model"`
}

const (
	LoginStarting    = "starting"
	LoginWaitingUser = "waiting_user"
	LoginVerifying   = "verifying"
	LoginSucceeded   = "succeeded"
	LoginFailed      = "failed"
	LoginCancelled   = "cancelled"
)

type LoginFlow struct {
	ID          string    `json:"id"`
	AgentID     string    `json:"agentId"`
	State       string    `json:"state"`
	URL         *string   `json:"url"`
	UserCode    *string   `json:"userCode"`
	NeedsInput  bool      `json:"needsInput"`
	InputPrompt *string   `json:"inputPrompt"`
	Output      string    `json:"output"`
	Message     *string   `json:"message"`
	StartedAt   time.Time `json:"startedAt"`
}

func (f LoginFlow) Done() bool {
	return f.State == LoginSucceeded || f.State == LoginFailed || f.State == LoginCancelled
}
