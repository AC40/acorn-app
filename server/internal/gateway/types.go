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
//     from the ResolveSecret hook, just before the call,
//  3. removes every secret value the call used, every secret the bot may
//     use, and the connection's own credentials from the result (also
//     base64 and URL-encoded forms) and puts [secret:NAME] in their place,
//  4. puts the lines of the FromOutside hook around what the server wrote.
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
	"net/url"
	"strings"

	"golang.org/x/oauth2"

	"acorn/internal/domain"
	"acorn/internal/tools"
)

// ApprovalInput describes a tool call that waits for approval. Args still
// hold the {{secret:NAME}} placeholders, never the values.
type ApprovalInput struct {
	domain.Session // the one that calls
	ConnectionID   string
	ConnectionName string
	Tool           string
	Args           json.RawMessage
	Annotations    tools.Annotations
	TurnID         string
}

// Hooks are implemented by the server. All are needed.
type Hooks struct {
	// Lookup returns a connection that botID may use. Return ErrNotFound
	// when it does not exist or the bot may not use it.
	Lookup func(ctx context.Context, botID, connID string) (domain.Connection, error)
	// Authenticate checks the bot bearer token of proxy requests.
	Authenticate func(ctx context.Context, botID, token string) error
	// Approve decides a tool call. It may block until the user decides.
	// denial is what the bot is told when the call is not allowed.
	Approve func(ctx context.Context, in ApprovalInput) (allowed bool, denial string)
	// FromOutside notes that a bot reads a result of a connection and
	// returns the lines to put around it.
	FromOutside func(ctx context.Context, in ApprovalInput) (begin, end string)
	// ResolveSecret returns the value of a secret for {{secret:NAME}}
	// placeholders and secretRefs. botID is "" for the settings of a
	// connection, which belong to the user, not to a bot. It gives an error if
	// the bot may not use the secret or it does not exist.
	ResolveSecret func(ctx context.Context, botID, name string) (string, error)
	// BotSecrets returns all secret values the bot may use (name → value),
	// so they are removed from results even when the call did not use them.
	BotSecrets func(ctx context.Context, botID string) (map[string]string, error)
	// SignIn asks the user to sign in to a connection again and waits. It
	// returns true once they did; else reason is what the bot is told.
	SignIn func(ctx context.Context, in SignInRequest) (ok bool, reason string)
	// OnSignedIn is called after a completed sign-in.
	OnSignedIn func(connID string)
	// SaveTools and LoadTools keep the last tool list of a connection as
	// JSON.
	SaveTools func(connID string, list []byte)
	LoadTools func(ctx context.Context, connID string) []byte
	// Tokens stores OAuth registrations and tokens (the caller seals them).
	Tokens TokenStore
	// OnStatus is called when a connection's status or tool list changes
	// (for connection.updated events), one after the other.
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
	// Access is the T3 Code access level a local key was made with.
	Access string `json:"access,omitempty"`
}

// madeFor reports whether the state belongs to the server at an address. The
// user can give a connection another address; the token of the old server must
// not go there.
func (st *OAuthState) madeFor(address string) bool {
	a, errA := url.Parse(st.Resource)
	b, errB := url.Parse(address)
	return errA == nil && errB == nil && a.Scheme == b.Scheme && strings.EqualFold(a.Host, b.Host)
}

// Status is the health of a connection, in words a person can read.
type Status struct {
	State string // ok | needs_auth | error | unknown
	Auth  string // none | oauth | header
	Tools []domain.ConnectionTool
	Error string
	Hint  string
}
