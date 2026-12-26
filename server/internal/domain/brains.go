package domain

import (
	"time"

	"acorn/internal/runtime"
)

// Brain selects what runs a bot. It is the same type the runtime contract uses.
type Brain = runtime.Brain

// HarnessKey identifies the agent/provider of a brain.
func HarnessKey(b Brain) string { return string(b.Kind) + ":" + b.AgentID + ":" + b.Provider }

// AgentInfo describes an ACP agent.
type AgentInfo struct {
	ID          string       `json:"id"`
	Name        string       `json:"name"`
	Description string       `json:"description"`
	Icon        *string      `json:"icon"`
	Version     string       `json:"version"`
	Installed   bool         `json:"installed"`
	Installing  bool         `json:"installing"`
	Auth        string       `json:"auth"` // ok | required | unknown
	AuthMethods []AuthMethod `json:"authMethods"`
	Ready       bool         `json:"ready"`
	Featured    bool         `json:"featured"`
	Models      []ModelInfo  `json:"models"`
	LastError   *string      `json:"lastError"`
	// Version is the newest version; bots run on InstalledVersion.
	InstalledVersion string `json:"installedVersion"`
	UpdateAvailable  bool   `json:"updateAvailable"`
	Updating         bool   `json:"updating"`
	// UpdateError says why the last update did not work; the agent goes on
	// with the version it has.
	UpdateError *string `json:"updateError"`
}

// AgentSettings is what holds for all agents.
type AgentSettings struct {
	// AutoUpdate installs a new version a day after it came out.
	AutoUpdate bool `json:"autoUpdate"`
}

// AuthMethod is a sign-in method of an agent.
type AuthMethod struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

// ModelInfo describes a model.
type ModelInfo struct {
	ID            string        `json:"id"`
	Name          string        `json:"name"`
	Description   *string       `json:"description"`
	ContextWindow *int          `json:"contextWindow"`
	Options       []ModelOption `json:"options"`
}

// ModelOption is a tunable of a model (e.g. effort).
type ModelOption struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Values  []string `json:"values"`
	Default string   `json:"default"`
}

// Provider kinds.
const (
	ProviderAnthropic        = "anthropic"
	ProviderOpenAI           = "openai"
	ProviderOpenRouter       = "openrouter"
	ProviderGoogle           = "google"
	ProviderOpenAICompatible = "openai_compatible"
	ProviderElevenLabs       = "elevenlabs" // voice, not a brain
	// ProviderVoiceServer is a speech server of the user (voice, too).
	ProviderVoiceServer = "voice_server"
)

// Provider purposes. A voice provider has no models and never shows in the
// picker of brains.
const (
	PurposeBrain = "brain"
	PurposeVoice = "voice"
)

// ProviderInfo describes an API-key provider.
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
}

// ProviderPurpose is what a provider of a kind is for.
func ProviderPurpose(kind string) string {
	if kind == ProviderElevenLabs || kind == ProviderVoiceServer {
		return PurposeVoice
	}
	return PurposeBrain
}

// ProviderInput is the body of PUT /api/providers/{id}.
type ProviderInput struct {
	APIKey  *string `json:"apiKey,omitempty"`
	BaseURL *string `json:"baseUrl,omitempty"`
	Name    *string `json:"name,omitempty"`
	Enabled *bool   `json:"enabled,omitempty"`
}

// Provider is a stored provider (server side record, key sealed).
type Provider struct {
	ID        string
	Name      string
	Kind      string
	BaseURL   string
	KeySealed []byte
	KeyHint   string
	Enabled   bool
	CreatedAt time.Time
	UpdatedAt time.Time
}

// BrainsResponse is GET /api/brains.
type BrainsResponse struct {
	Agents    []AgentInfo    `json:"agents"`
	Providers []ProviderInfo `json:"providers"`
	// Favorites are the models the user marked, in the order they did it.
	// A model of an agent that is gone stays in the list.
	Favorites []FavoriteModel `json:"favorites"`
}

// FavoriteModel names a model of an agent ("acp") or a provider ("api").
type FavoriteModel struct {
	Kind     runtime.BrainKind `json:"kind"`
	AgentID  string            `json:"agentId,omitempty"`
	Provider string            `json:"provider,omitempty"`
	Model    string            `json:"model"`
}

// Login flow states.
const (
	LoginStarting    = "starting"
	LoginWaitingUser = "waiting_user"
	LoginVerifying   = "verifying"
	LoginSucceeded   = "succeeded"
	LoginFailed      = "failed"
	LoginCancelled   = "cancelled"
)

// LoginFlow is an agent sign-in running on the server.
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

// Done reports whether the flow has ended.
func (f LoginFlow) Done() bool {
	return f.State == LoginSucceeded || f.State == LoginFailed || f.State == LoginCancelled
}
