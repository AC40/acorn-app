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

type ApprovalInput struct {
	domain.Session
	ConnectionID   string
	ConnectionName string
	Tool           string
	Args           json.RawMessage
	Annotations    tools.Annotations
	TurnID         string
}

type Hooks struct {
	Lookup        func(ctx context.Context, botID, connID string) (domain.Connection, error)
	Authenticate  func(ctx context.Context, botID, token string) error
	Approve       func(ctx context.Context, in ApprovalInput) (allowed bool, denial string)
	FromOutside   func(ctx context.Context, in ApprovalInput) (begin, end string)
	ResolveSecret func(ctx context.Context, botID, name string) (string, error)
	BotSecrets    func(ctx context.Context, botID string) (map[string]string, error)
	SignIn        func(ctx context.Context, in SignInRequest) (ok bool, reason string)
	OnSignedIn    func(connID string)
	SaveTools     func(connID string, list []byte)
	LoadTools     func(ctx context.Context, connID string) []byte
	Tokens        TokenStore
	OnStatus      func(connID string, st Status)
}

var ErrNotFound = errors.New("gateway: connection not found")

type TokenStore interface {
	LoadOAuth(ctx context.Context, connID string) (*OAuthState, error)
	SaveOAuth(ctx context.Context, connID string, st *OAuthState) error
	DeleteOAuth(ctx context.Context, connID string) error
}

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
	Local           string        `json:"local,omitempty"`
	Access          string        `json:"access,omitempty"`
}

func (st *OAuthState) madeFor(address string) bool {
	a, errA := url.Parse(st.Resource)
	b, errB := url.Parse(address)
	return errA == nil && errB == nil && a.Scheme == b.Scheme && strings.EqualFold(a.Host, b.Host)
}

type Status struct {
	State string
	Auth  string
	Tools []domain.ConnectionTool
	Error string
	Hint  string
}
