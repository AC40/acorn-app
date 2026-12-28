package domain

import (
	"time"
)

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

type SecretInput struct {
	Name        *string            `json:"name,omitempty"`
	Label       *string            `json:"label,omitempty"`
	Value       *string            `json:"value,omitempty"`
	Description *string            `json:"description,omitempty"`
	BotIDs      Optional[[]string] `json:"botIds"`
}

type NameValue struct {
	Name      string  `json:"name"`
	Value     *string `json:"value,omitempty"`
	SecretRef *string `json:"secretRef,omitempty"`
}

type ConnectionInput struct {
	Name      string      `json:"name"`
	Transport string      `json:"transport"`
	URL       *string     `json:"url,omitempty"`
	Headers   []NameValue `json:"headers,omitempty"`
	Command   *string     `json:"command,omitempty"`
	Args      []string    `json:"args,omitempty"`
	Env       []NameValue `json:"env,omitempty"`
	BotIDs    []string    `json:"botIds"`
}

type ConnectionTool struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	ReadOnly    *bool  `json:"readOnly"`
	Destructive *bool  `json:"destructive"`
}

type Connection struct {
	ConnectionInput
	ID          string           `json:"id"`
	Status      string           `json:"status"`
	Auth        string           `json:"auth"`
	Tools       []ConnectionTool `json:"tools"`
	LastError   *string          `json:"lastError"`
	CreatedAt   time.Time        `json:"createdAt"`
	UpdatedAt   time.Time        `json:"updatedAt"`
	OAuthSealed []byte           `json:"-"`
}

type ConnectionTemplate struct {
	ID          string          `json:"id"`
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Icon        *string         `json:"icon"`
	Input       ConnectionInput `json:"input"`
	Auth        string          `json:"auth"`
	Secrets     []string        `json:"secrets"`
	Needs       []TemplateNeed  `json:"needs"`
	DocsURL     *string         `json:"docsUrl"`
}

type TemplateNeed struct {
	Kind        string  `json:"kind"`
	ID          *string `json:"id,omitempty"`
	Label       string  `json:"label"`
	Description string  `json:"description"`
	URL         *string `json:"url,omitempty"`
}
