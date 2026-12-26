package domain

import (
	"time"
)

// Secret is the public view of a secret (never the value).
type Secret struct {
	ID          string     `json:"id"`
	Name        string     `json:"name"`
	Label       string     `json:"label"`
	Description string     `json:"description"`
	BotIDs      []string   `json:"botIds"`
	ValueHint   string     `json:"valueHint"`
	CreatedAt   time.Time  `json:"createdAt"`
	UpdatedAt   time.Time  `json:"updatedAt"`
	LastUsedAt  *time.Time `json:"lastUsedAt"`
	UseCount    int64      `json:"useCount"`
}

// SecretInput creates or patches a secret.
type SecretInput struct {
	Name        *string            `json:"name,omitempty"`
	Label       *string            `json:"label,omitempty"`
	Value       *string            `json:"value,omitempty"`
	Description *string            `json:"description,omitempty"`
	BotIDs      Optional[[]string] `json:"botIds"`
}

// NameValue is a header or env entry of a connection. Exactly one of Value
// or SecretRef is set; SecretRef names a secret.
type NameValue struct {
	Name      string  `json:"name"`
	Value     *string `json:"value,omitempty"`
	SecretRef *string `json:"secretRef,omitempty"`
}

// ConnectionInput creates a connection.
type ConnectionInput struct {
	Name      string      `json:"name"`
	Transport string      `json:"transport"` // http | stdio
	URL       *string     `json:"url,omitempty"`
	Headers   []NameValue `json:"headers,omitempty"`
	Command   *string     `json:"command,omitempty"`
	Args      []string    `json:"args,omitempty"`
	Env       []NameValue `json:"env,omitempty"`
	BotIDs    []string    `json:"botIds"`
}

// ConnectionTool is a cached tool of a connection.
type ConnectionTool struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	ReadOnly    *bool  `json:"readOnly"`
	Destructive *bool  `json:"destructive"`
}

// Connection is a user MCP server.
type Connection struct {
	ConnectionInput
	ID        string           `json:"id"`
	Status    string           `json:"status"` // ok | needs_auth | error | unknown
	Auth      string           `json:"auth"`   // none | oauth | header
	Tools     []ConnectionTool `json:"tools"`
	LastError *string          `json:"lastError"`
	CreatedAt time.Time        `json:"createdAt"`
	UpdatedAt time.Time        `json:"updatedAt"`
	// OAuthSealed is the sealed OAuth token blob; never sent to clients.
	OAuthSealed []byte `json:"-"`
}

// ConnectionTemplate is a well-known MCP server.
type ConnectionTemplate struct {
	ID          string          `json:"id"`
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Icon        *string         `json:"icon"`
	Input       ConnectionInput `json:"input"`
	Auth        string          `json:"auth"`
	Secrets     []string        `json:"secrets"`
	// Needs lists what the user must provide (sign-in, secrets, inputs for
	// {{input:ID}} placeholders in Input.Args).
	Needs   []TemplateNeed `json:"needs"`
	DocsURL *string        `json:"docsUrl"`
}

// TemplateNeed is one thing a connection template needs from the user.
type TemplateNeed struct {
	// Kind is "signin", "secret" or "input".
	Kind        string  `json:"kind"`
	ID          *string `json:"id,omitempty"`
	Label       string  `json:"label"`
	Description string  `json:"description"`
	URL         *string `json:"url,omitempty"`
}
