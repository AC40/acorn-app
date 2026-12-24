// Package gateway connects Acorn bots to the user's MCP connections.
//
// One upstream MCP client exists per connection (a stdio process the server
// starts, or a remote Streamable HTTP / SSE server). It starts on first use,
// restarts after a crash, and caches the tool list. Each bot that may use a
// connection reaches it at /mcp/bots/{botId}/conn/{connId}; the gateway
// re-exposes the upstream tools there and, on every tools/call:
//
//  1. asks the Approve hook (it may block while the user decides),
//  2. replaces {{secret:NAME}} placeholders in the arguments with values
//     from the SecretResolver, just before the call,
//  3. removes every secret value the call used, every secret the bot may
//     use, and the connection's own credentials from the result (also
//     base64 and URL-encoded forms) and puts [secret:NAME] in their place,
//  4. reports the call to the Audit hook.
//
// Remote servers that need OAuth 2.1 are supported: discovery (protected
// resource metadata and authorization server metadata), dynamic client
// registration, PKCE, an authorization URL for the client app, the callback
// at /oauth/callback, token storage through TokenStore, and refresh.
package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"golang.org/x/oauth2"

	"acorn/internal/tools"
)

// Connection is one MCP server configured by the user. It mirrors the
// protocol type ConnectionInput plus the id.
type Connection struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Transport is "http" (Streamable HTTP, falls back to SSE), "sse"
	// (legacy HTTP+SSE) or "stdio".
	Transport string      `json:"transport"`
	URL       string      `json:"url,omitempty"`
	Headers   []NameValue `json:"headers,omitempty"`
	Command   string      `json:"command,omitempty"`
	Args      []string    `json:"args,omitempty"`
	Env       []NameValue `json:"env,omitempty"`
	// Dir is the working folder of a stdio process. Default Options.StdioDir.
	Dir string `json:"dir,omitempty"`
	// OAuthClientID and OAuthClientSecretRef are for servers that do not
	// support dynamic client registration (pre-registered OAuth app).
	OAuthClientID        string   `json:"oauthClientId,omitempty"`
	OAuthClientSecretRef string   `json:"oauthClientSecretRef,omitempty"`
	OAuthScopes          []string `json:"oauthScopes,omitempty"`
}

// NameValue is a header or environment variable. Value may contain
// {{secret:NAME}} placeholders; SecretRef names a secret whose value is the
// whole value. SecretRef wins when both are set.
type NameValue struct {
	Name      string `json:"name"`
	Value     string `json:"value,omitempty"`
	SecretRef string `json:"secretRef,omitempty"`
}

// SecretResolver returns the value of a secret for a bot. The gateway calls
// it with botID "" for secrets referenced by connection settings (headers,
// env, OAuth client secret), which belong to the user, not to a bot.
// Return an error if the bot may not use the secret or it does not exist.
type SecretResolver func(ctx context.Context, botID, name string) (string, error)

// ApprovalInput describes a tool call that waits for approval. Args still
// hold the {{secret:NAME}} placeholders, never the values.
type ApprovalInput struct {
	BotID          string
	ConnectionID   string
	ConnectionName string
	Tool           string
	Args           json.RawMessage
	Annotations    tools.Annotations
	TurnID         string
	// GroupID is the group chat whose session made the call ("" = the
	// bot's own thread), from the X-Acorn-Group header.
	GroupID string
	// TaskID is the background task whose session made the call, from the
	// X-Acorn-Task header.
	TaskID string
}

// AuditEvent describes a finished (or refused) tool call. Args hold the
// placeholders; Result is the scrubbed text the bot received (truncated).
type AuditEvent struct {
	Time           time.Time
	BotID          string
	ConnectionID   string
	ConnectionName string
	Tool           string
	Args           json.RawMessage
	TurnID         string
	// Outcome is "ok", "tool_error", "denied", "secret_error" or "failed".
	Outcome     string
	Reason      string
	SecretsUsed []string
	Result      string
	Duration    time.Duration
}

// Hooks are implemented by the server.
type Hooks struct {
	// Lookup returns a connection that botID may use. Return ErrNotFound
	// when it does not exist or the bot may not use it.
	Lookup func(ctx context.Context, botID, connID string) (Connection, error)
	// Authenticate checks the bot bearer token of proxy requests.
	Authenticate func(ctx context.Context, botID, token string) error
	// Approve decides a tool call. It may block until the user decides.
	// Nil means allow everything.
	Approve func(ctx context.Context, in ApprovalInput) (allowed bool, reason string)
	// FromOutside notes that a bot reads a result of a connection and
	// returns the lines to put around it. Optional.
	FromOutside func(ctx context.Context, in ApprovalInput) (begin, end string)
	// ResolveSecret resolves {{secret:NAME}} placeholders and secretRefs.
	ResolveSecret SecretResolver
	// BotSecrets returns all secret values the bot may use (name → value),
	// so they are removed from results even when the call did not use them.
	BotSecrets func(ctx context.Context, botID string) (map[string]string, error)
	// SignIn asks the user to sign in to a connection again and waits. It
	// returns true once they did; else reason is what the bot is told.
	// Optional.
	SignIn func(ctx context.Context, in SignInRequest) (ok bool, reason string)
	// OnSignedIn is called after a completed sign-in. Optional.
	OnSignedIn func(connID string)
	// SaveTools and LoadTools keep the last tool list of a connection as
	// JSON. Optional.
	SaveTools func(connID string, list []byte)
	LoadTools func(ctx context.Context, connID string) []byte
	// Audit receives every call. Optional.
	Audit func(ctx context.Context, ev AuditEvent)
	// Tokens stores OAuth registrations and tokens (the caller seals them).
	Tokens TokenStore
	// OnStatus is called when a connection's status or tool list changes
	// (for connection.updated events). Optional.
	OnStatus func(connID string, st Status)
}

// ErrNotFound means the connection does not exist or the bot may not use it.
var ErrNotFound = errors.New("gateway: connection not found")

// TokenStore keeps OAuth state per connection. Seal it at rest.
type TokenStore interface {
	// LoadOAuth returns the stored state, or nil, nil when there is none.
	LoadOAuth(ctx context.Context, connID string) (*OAuthState, error)
	SaveOAuth(ctx context.Context, connID string, st *OAuthState) error
	DeleteOAuth(ctx context.Context, connID string) error
}

// OAuthState is the OAuth client registration and token of a connection.
type OAuthState struct {
	Issuer          string        `json:"issuer"`
	AuthURL         string        `json:"authUrl"`
	TokenURL        string        `json:"tokenUrl"`
	RegistrationURL string        `json:"registrationUrl,omitempty"`
	ClientID        string        `json:"clientId"`
	ClientSecret    string        `json:"clientSecret,omitempty"`
	TokenAuthMethod string        `json:"tokenAuthMethod,omitempty"`
	RedirectURL     string        `json:"redirectUrl"`
	Resource        string        `json:"resource,omitempty"`
	Scopes          []string      `json:"scopes,omitempty"`
	Token           *oauth2.Token `json:"token,omitempty"`
	// Local is "t3-local" for keys the gateway got from T3 Code on this
	// machine by itself (see t3local.go).
	Local string `json:"local,omitempty"`
	// Access is the T3 Code access level a local key was made with. Empty
	// (keys from before it was stored) means T3DefaultAccess.
	Access string `json:"access,omitempty"`
}

// Status is the health of a connection, in words a person can read.
type Status struct {
	// State is "ok", "needs_auth", "error" or "unknown".
	State string `json:"status"`
	// Auth is "none", "oauth" or "header".
	Auth    string     `json:"auth"`
	Tools   []ToolInfo `json:"tools"`
	Error   string     `json:"lastError,omitempty"`
	Hint    string     `json:"hint,omitempty"`
	Updated time.Time  `json:"updatedAt"`
}

// ToolInfo is one upstream tool, as shown in the apps.
type ToolInfo struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	ReadOnly    *bool  `json:"readOnly"`
	Destructive *bool  `json:"destructive"`
}
