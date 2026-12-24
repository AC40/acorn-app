package gateway

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"html/template"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/oauthex"
	"golang.org/x/oauth2"
)

// CallbackPath is where the authorization server sends the browser back.
const CallbackPath = "/oauth/callback"

const pendingTTL = 15 * time.Minute

type pendingAuth struct {
	connID       string
	verifier     string
	cfg          *oauth2.Config
	state        OAuthState
	issSupported bool
	created      time.Time
	// returnURL is where the browser goes after the callback (the app's
	// acorn://oauth-done link), "" for the plain "close this window" page.
	returnURL string
}

// SetOAuthReturn sets where the browser is sent after the callback of the
// flow with this state (an app link such as acorn://oauth-done?connection=…).
func (s *Service) SetOAuthReturn(state, returnURL string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p := s.pending[state]; p != nil {
		p.returnURL = returnURL
	}
}

// OAuthStart is the result of StartOAuth.
type OAuthStart struct {
	// URL is the authorization URL the client app opens in a browser.
	URL string `json:"url"`
	// State identifies the flow (also part of URL).
	State string `json:"state"`
	// Callback says where the sign-in comes back: "server" (this server's
	// /oauth/callback) or "loopback" (the client app receives it on its own
	// 127.0.0.1 address and hands it over with FinishOAuth).
	Callback string `json:"callback"`
}

// LoopbackRedirect checks a return address offered by a client app. It must
// be plain http on the loopback interface with a port (RFC 8252 section
// 7.3); anything else would let a sign-in code leave the user's device.
func LoopbackRedirect(raw string) (string, bool) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Port() == "" {
		return "", false
	}
	switch u.Hostname() {
	case "127.0.0.1", "localhost", "::1":
		return u.String(), true
	}
	return "", false
}

// redirectFor picks the return address of a sign-in. A server reached over
// https receives it itself: that works from every device. A server reached
// over plain http (a home network, a tailnet) cannot, because sign-in
// servers refuse http return addresses that are not local; then the client
// app's loopback address is used.
func (s *Service) redirectFor(loopback string) (redirect, via string) {
	public := strings.TrimSpace(s.opts.PublicURL)
	if lb, ok := LoopbackRedirect(loopback); ok && !strings.HasPrefix(strings.ToLower(public), "https://") {
		return lb, "loopback"
	}
	if public == "" {
		return "", ""
	}
	return s.RedirectURL(), "server"
}

// Discovery is what OAuth discovery found for a server.
type Discovery struct {
	Resource         string
	ResourceMetadata *oauthex.ProtectedResourceMetadata
	AuthServer       *oauthex.AuthServerMeta
	Scopes           []string
}

func (s *Service) oauthHTTPClient() *http.Client {
	return &http.Client{Transport: s.baseTransport(), Timeout: 30 * time.Second}
}

// RedirectURL is the OAuth redirect URI registered for this server.
func (s *Service) RedirectURL() string {
	return strings.TrimRight(s.opts.PublicURL, "/") + CallbackPath
}

// Discover runs OAuth discovery for a remote connection: it probes the MCP
// URL for a WWW-Authenticate challenge, reads the protected resource
// metadata (RFC 9728) and the authorization server metadata (RFC 8414 or
// OpenID discovery).
func (s *Service) Discover(ctx context.Context, c Connection) (*Discovery, error) {
	if c.URL == "" {
		return nil, &HumanError{State: "error", Message: "Only connections with a URL can sign in."}
	}
	hc := s.oauthHTTPClient()
	challenges := s.probe(ctx, c, hc)
	var metaURL string
	var chScopes []string
	for _, ch := range challenges {
		if strings.EqualFold(ch.Scheme, "bearer") {
			if v := ch.Params["resource_metadata"]; v != "" {
				metaURL = v
			}
			if v := ch.Params["scope"]; v != "" {
				chScopes = strings.Fields(v)
			}
		}
	}
	d := &Discovery{Resource: c.URL}
	for _, cand := range prmCandidates(metaURL, c.URL) {
		prm, err := oauthex.GetProtectedResourceMetadata(ctx, cand[0], cand[1], hc)
		if err != nil || prm == nil {
			continue
		}
		if len(prm.AuthorizationServers) == 0 {
			return nil, &HumanError{State: "error", Message: "The server's sign-in settings name no authorization server.", Hint: "The server is misconfigured; contact its provider."}
		}
		d.ResourceMetadata = prm
		d.Resource = prm.Resource
		break
	}
	var issuer string
	if d.ResourceMetadata != nil {
		issuer = d.ResourceMetadata.AuthorizationServers[0]
	} else {
		// 2025-03-26 fallback: the MCP server's origin is the auth server.
		u, err := url.Parse(c.URL)
		if err != nil {
			return nil, err
		}
		issuer = u.Scheme + "://" + u.Host
	}
	asm, err := auth.GetAuthServerMetadata(ctx, issuer, hc)
	if err != nil {
		return nil, &HumanError{State: "error", Err: err, Message: "The sign-in server's settings could not be read: " + err.Error() + "."}
	}
	if asm == nil {
		asm = &oauthex.AuthServerMeta{
			Issuer:                issuer,
			AuthorizationEndpoint: issuer + "/authorize",
			TokenEndpoint:         issuer + "/token",
			RegistrationEndpoint:  issuer + "/register",
		}
	}
	if len(asm.CodeChallengeMethodsSupported) > 0 && !slices.Contains(asm.CodeChallengeMethodsSupported, "S256") {
		return nil, &HumanError{State: "error", Message: "The sign-in server does not support PKCE (S256), which is required.", Hint: "This server cannot be connected safely."}
	}
	d.AuthServer = asm
	switch {
	case len(c.OAuthScopes) > 0:
		d.Scopes = c.OAuthScopes
	case len(chScopes) > 0:
		d.Scopes = chScopes
	case d.ResourceMetadata != nil:
		d.Scopes = d.ResourceMetadata.ScopesSupported
	}
	if slices.Contains(asm.ScopesSupported, "offline_access") && len(d.Scopes) > 0 && !slices.Contains(d.Scopes, "offline_access") {
		d.Scopes = append(slices.Clone(d.Scopes), "offline_access")
	}
	return d, nil
}

// probe sends an unauthenticated initialize and returns the challenges.
func (s *Service) probe(ctx context.Context, c Connection, hc *http.Client) []oauthex.Challenge {
	body := []byte(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"acorn","version":"probe"}}}`)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.URL, bytes.NewReader(body))
	if err != nil {
		return nil
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	resp, err := hc.Do(req)
	if err != nil {
		return nil
	}
	resp.Body.Close()
	cs, _ := oauthex.ParseWWWAuthenticate(resp.Header.Values("WWW-Authenticate"))
	return cs
}

// prmCandidates lists [metadataURL, resource] pairs to try (MCP spec order).
func prmCandidates(metaURL, resource string) [][2]string {
	var out [][2]string
	if metaURL != "" {
		out = append(out, [2]string{metaURL, resource})
	}
	u, err := url.Parse(resource)
	if err != nil {
		return out
	}
	m := *u
	m.RawQuery, m.Fragment = "", ""
	if p := strings.Trim(u.Path, "/"); p != "" {
		m.Path = "/.well-known/oauth-protected-resource/" + p
		out = append(out, [2]string{m.String(), resource})
	}
	m.Path = "/.well-known/oauth-protected-resource"
	root := *u
	root.Path, root.RawQuery, root.Fragment = "", "", ""
	out = append(out, [2]string{m.String(), root.String()})
	return out
}

// StartOAuth discovers the server's sign-in, registers Acorn as a client
// when needed (dynamic client registration), and returns the authorization
// URL with PKCE for the client app to open.
func (s *Service) StartOAuth(ctx context.Context, c Connection) (*OAuthStart, error) {
	return s.StartOAuthVia(ctx, c, "")
}

// StartOAuthVia is StartOAuth for a client app that can receive the sign-in
// itself: loopback is its http://127.0.0.1:port/… address ("" when it has
// none). See redirectFor for which address is used.
func (s *Service) StartOAuthVia(ctx context.Context, c Connection, loopback string) (*OAuthStart, error) {
	if s.hooks.Tokens == nil {
		return nil, errors.New("gateway: no token store")
	}
	if s.IsLocalT3(c) {
		s.markT3Stale(c.ID)
		return nil, &HumanError{State: "error", Message: "Acorn signs in to T3 Code on this server by itself.", Hint: "Press Test: Acorn gets a new key."}
	}
	redirect, via := s.redirectFor(loopback)
	if redirect == "" {
		return nil, &HumanError{State: "error", Message: "The server's public URL is not set, so sign-in cannot return to it.", Hint: "Set the public URL in the server settings, or sign in from the Acorn app on a Mac."}
	}
	d, err := s.Discover(ctx, c)
	if err != nil {
		return nil, err
	}
	asm := d.AuthServer
	prev, _ := s.hooks.Tokens.LoadOAuth(ctx, c.ID)

	st := OAuthState{
		Issuer: asm.Issuer, AuthURL: asm.AuthorizationEndpoint, TokenURL: asm.TokenEndpoint,
		RegistrationURL: asm.RegistrationEndpoint, RedirectURL: redirect, Resource: d.Resource, Scopes: d.Scopes,
	}
	switch {
	case c.OAuthClientID != "":
		st.ClientID = c.OAuthClientID
		if c.OAuthClientSecretRef != "" {
			if s.hooks.ResolveSecret == nil {
				return nil, errors.New("gateway: no secret resolver")
			}
			v, err := s.hooks.ResolveSecret(ctx, "", c.OAuthClientSecretRef)
			if err != nil {
				return nil, &HumanError{State: "error", Err: err, Message: "The OAuth client secret could not be read.", Hint: "Check the secret " + c.OAuthClientSecretRef + "."}
			}
			st.ClientSecret = v
			st.TokenAuthMethod = "client_secret_post"
		} else {
			st.TokenAuthMethod = "none"
		}
	case prev != nil && prev.ClientID != "" && prev.Issuer == asm.Issuer && prev.RedirectURL == redirect && prev.RegistrationURL != "":
		// Reuse the earlier registration.
		st.ClientID, st.ClientSecret, st.TokenAuthMethod = prev.ClientID, prev.ClientSecret, prev.TokenAuthMethod
	case asm.RegistrationEndpoint != "":
		method := "none"
		if len(asm.TokenEndpointAuthMethodsSupported) > 0 && !slices.Contains(asm.TokenEndpointAuthMethodsSupported, "none") {
			method = "client_secret_post"
			if !slices.Contains(asm.TokenEndpointAuthMethodsSupported, method) {
				method = "client_secret_basic"
			}
		}
		meta := &oauthex.ClientRegistrationMetadata{
			RedirectURIs:            []string{redirect},
			TokenEndpointAuthMethod: method,
			GrantTypes:              []string{"authorization_code", "refresh_token"},
			ResponseTypes:           []string{"code"},
			ClientName:              s.opts.ClientName,
			Scope:                   strings.Join(d.Scopes, " "),
		}
		reg, err := oauthex.RegisterClient(ctx, asm.RegistrationEndpoint, meta, s.oauthHTTPClient())
		if err != nil {
			he := &HumanError{State: "error", Err: err, Message: "Acorn could not register with the sign-in server: " + err.Error() + ".",
				Hint: "Try again. If it keeps failing, create an OAuth app at the provider and enter its client id in the connection settings."}
			if via == "server" && strings.HasPrefix(strings.ToLower(redirect), "http://") {
				he.Message = "This service only lets you sign in through an https address or through the app on your own device, and this Acorn server is reached over plain http."
				he.Hint = "Update the Acorn app and sign in again: a current app receives the sign-in itself. Or give the server an https address and set it as the public URL."
			}
			return nil, he
		}
		st.ClientID, st.ClientSecret = reg.ClientID, reg.ClientSecret
		st.TokenAuthMethod = method
		if reg.TokenEndpointAuthMethod != "" {
			st.TokenAuthMethod = reg.TokenEndpointAuthMethod
		}
	default:
		return nil, &HumanError{State: "error", Message: "This server does not let apps register for sign-in on their own.",
			Hint: "Create an OAuth app at the provider and enter its client id (and secret) in the connection settings, or use an API key header."}
	}
	if prev != nil {
		st.Token = prev.Token // keep working until the new sign-in completes
	}
	if err := s.hooks.Tokens.SaveOAuth(ctx, c.ID, &st); err != nil {
		return nil, err
	}

	cfg := oauthConfig(&st)
	verifier := oauth2.GenerateVerifier()
	state := randomString(24)
	opts := []oauth2.AuthCodeOption{oauth2.S256ChallengeOption(verifier)}
	if d.Resource != "" {
		opts = append(opts, oauth2.SetAuthURLParam("resource", d.Resource))
	}
	authURL := cfg.AuthCodeURL(state, opts...)

	s.mu.Lock()
	now := time.Now()
	for k, p := range s.pending {
		if now.Sub(p.created) > pendingTTL {
			delete(s.pending, k)
		}
	}
	s.pending[state] = &pendingAuth{connID: c.ID, verifier: verifier, cfg: cfg, state: st, issSupported: asm.AuthorizationResponseIssParameterSupported, created: now}
	s.mu.Unlock()
	return &OAuthStart{URL: authURL, State: state, Callback: via}, nil
}

func oauthConfig(st *OAuthState) *oauth2.Config {
	style := oauth2.AuthStyleAutoDetect
	switch st.TokenAuthMethod {
	case "client_secret_post", "none":
		style = oauth2.AuthStyleInParams
	case "client_secret_basic":
		style = oauth2.AuthStyleInHeader
	}
	return &oauth2.Config{
		ClientID:     st.ClientID,
		ClientSecret: st.ClientSecret,
		Endpoint:     oauth2.Endpoint{AuthURL: st.AuthURL, TokenURL: st.TokenURL, AuthStyle: style},
		RedirectURL:  st.RedirectURL,
		Scopes:       st.Scopes,
	}
}

func randomString(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// CompleteOAuth exchanges the code from the callback for a token and stores
// it. It returns the connection id.
func (s *Service) CompleteOAuth(ctx context.Context, state, code, iss string) (string, error) {
	s.mu.Lock()
	p := s.pending[state]
	delete(s.pending, state)
	s.mu.Unlock()
	if p == nil || time.Since(p.created) > pendingTTL {
		return "", &HumanError{State: "error", Message: "This sign-in link is old or was already used.", Hint: "Start the sign-in again from the app."}
	}
	// RFC 9207: the issuer in the response must match.
	if iss != "" && strings.TrimRight(iss, "/") != strings.TrimRight(p.state.Issuer, "/") {
		return p.connID, &HumanError{State: "error", Message: "The sign-in answer came from an unexpected server.", Hint: "Start the sign-in again."}
	}
	if iss == "" && p.issSupported {
		return p.connID, &HumanError{State: "error", Message: "The sign-in answer did not say which server sent it.", Hint: "Start the sign-in again."}
	}
	ctx = context.WithValue(ctx, oauth2.HTTPClient, s.oauthHTTPClient())
	opts := []oauth2.AuthCodeOption{oauth2.VerifierOption(p.verifier)}
	if p.state.Resource != "" {
		opts = append(opts, oauth2.SetAuthURLParam("resource", p.state.Resource))
	}
	tok, err := p.cfg.Exchange(ctx, code, opts...)
	if err != nil {
		return p.connID, &HumanError{State: "error", Err: err, Message: "The sign-in code could not be exchanged for a token: " + err.Error() + ".", Hint: "Start the sign-in again."}
	}
	st := p.state
	st.Token = tok
	if err := s.hooks.Tokens.SaveOAuth(ctx, p.connID, &st); err != nil {
		return p.connID, err
	}
	s.mu.Lock()
	u := s.upstreams[p.connID]
	s.mu.Unlock()
	if u != nil {
		// Reconnect with the new token on next use.
		u.mu.Lock()
		cs := u.session
		u.session = nil
		u.failures = 0
		u.mu.Unlock()
		if cs != nil {
			cs.Close()
		}
	}
	return p.connID, nil
}

// FinishOAuth takes the answer of the sign-in server (the query of the
// callback: state, code, iss, or error and error_description), stores the
// token and reports the connection as signed in. The server's own callback
// page and client apps that received the answer on their loopback address
// both end here. The connection id is returned when the flow is known, also
// with an error.
func (s *Service) FinishOAuth(ctx context.Context, q url.Values) (string, error) {
	if e := q.Get("error"); e != "" {
		s.mu.Lock()
		connID := ""
		if p := s.pending[q.Get("state")]; p != nil {
			connID = p.connID
		}
		delete(s.pending, q.Get("state"))
		s.mu.Unlock()
		desc := q.Get("error_description")
		if desc == "" {
			desc = e
		}
		return connID, &HumanError{State: "error", Message: "Sign-in was not completed. The service said: " + desc + ".", Hint: "Try again in Acorn."}
	}
	connID, err := s.CompleteOAuth(ctx, q.Get("state"), q.Get("code"), q.Get("iss"))
	if err != nil {
		return connID, err
	}
	if s.hooks.OnSignedIn != nil {
		go s.hooks.OnSignedIn(connID)
	}
	if s.hooks.OnStatus != nil {
		go s.hooks.OnStatus(connID, Status{State: "unknown", Auth: "oauth", Tools: []ToolInfo{}, Updated: time.Now().UTC(), Hint: "Signed in. Testing the connection."})
	}
	return connID, nil
}

// SignOut deletes the stored token of a connection.
func (s *Service) SignOut(ctx context.Context, connID string) error {
	s.Invalidate(connID)
	if s.hooks.Tokens == nil {
		return nil
	}
	return s.hooks.Tokens.DeleteOAuth(ctx, connID)
}

var callbackPage = template.Must(template.New("cb").Parse(`<!doctype html>
<html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>{{.Title}}</title>
<style>body{font:16px -apple-system,system-ui,sans-serif;display:flex;min-height:90vh;align-items:center;justify-content:center;background:#faf8f5;color:#222}
main{max-width:28rem;text-align:center;padding:2rem}h1{font-size:1.4rem}p{color:#555}
a.btn{display:inline-block;margin-top:.5rem;padding:.6rem 1.2rem;border-radius:999px;background:#2f2a24;color:#fff;text-decoration:none}</style></head>
<body><main><svg width="88" height="88" viewBox="0 0 80 80" aria-hidden="true"><path fill="#855333" d="M30.0 50.2L43.7 22.2v3L30.0 53.2zM43.7 22.2L36.5 1.4v3L43.7 25.2zM36.5 1.4L22.9 29.4v3L36.5 4.4zM22.9 29.4L30.0 50.2v3L22.9 32.4z"/><path fill="#c87c46" d="M30.0 50.2 43.7 22.2 36.5 1.4 22.9 29.4z"/><path fill="#976843" d="M7.6 38.9L30.2 76.6v3L7.6 41.9zM30.2 76.6L45.3 16.2v3L30.2 79.6zM45.3 16.2L7.6 38.9v3L45.3 19.2z"/><path fill="#e8a061" d="M7.6 38.9 30.2 76.6 45.3 16.2z"/><path fill="#723e23" d="M67.9 53.9L45.3 16.2v3L67.9 56.9zM45.3 16.2L30.2 76.6v3L45.3 19.2zM30.2 76.6L67.9 53.9v3L30.2 79.6z"/><path fill="#a9592b" d="M67.9 53.9 45.3 16.2 30.2 76.6z"/><circle cx="23.3" cy="46.2" r="4.6" fill="#2b1a14"/><circle cx="22.0" cy="44.7" r="1.3" fill="#fff"/><circle cx="50.6" cy="53.0" r="4.6" fill="#2b1a14"/><circle cx="49.3" cy="51.5" r="1.3" fill="#fff"/><path fill="#a29283" d="M29.7 33.1L35.1 11.7v3L29.7 36.1zM35.1 11.7L8.4 27.8v3L35.1 14.7zM8.4 27.8L29.7 33.1v3L8.4 30.8z"/><path fill="#f9e5ca" d="M29.7 33.1 35.1 11.7 8.4 27.8z"/><path fill="#9c795a" d="M29.7 33.1L51.1 38.4v3L29.7 36.1zM51.1 38.4L56.4 17.1v3L51.1 41.4zM56.4 17.1L35.1 11.7v3L56.4 20.1zM35.1 11.7L29.7 33.1v3L35.1 14.7z"/><path fill="#efbc88" d="M29.7 33.1 51.1 38.4 56.4 17.1 35.1 11.7z"/><path fill="#613521" d="M51.1 38.4L72.4 43.7v3L51.1 41.4zM72.4 43.7L56.4 17.1v3L72.4 46.7zM56.4 17.1L51.1 38.4v3L56.4 20.1z"/><path fill="#8d4b27" d="M51.1 38.4 72.4 43.7 56.4 17.1z"/></svg><h1>{{.Title}}</h1><p>{{.Body}}</p>{{if .Link}}<a class="btn" href="{{.Link}}">Back to Acorn</a>{{end}}</main></body></html>`))

// OAuthCallbackHandler serves /oauth/callback.
func (s *Service) OAuthCallbackHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		s.mu.Lock()
		returnURL := ""
		if p := s.pending[q.Get("state")]; p != nil {
			returnURL = p.returnURL
		}
		s.mu.Unlock()
		page := func(code int, title, body string) {
			w.WriteHeader(code)
			callbackPage.Execute(w, map[string]any{"Title": title, "Body": body, "Link": template.URL(returnURL)})
		}
		if _, err := s.FinishOAuth(r.Context(), q); err != nil {
			msg := err.Error()
			var he *HumanError
			if errors.As(err, &he) {
				msg = he.Message + " " + he.Hint
			}
			title := "Sign-in failed"
			if q.Get("error") != "" {
				title = "Sign-in was not completed"
			}
			page(http.StatusBadRequest, title, msg+" You can close this window.")
			return
		}
		if returnURL != "" {
			// Back to the app: the in-app browser sheet closes by itself.
			http.Redirect(w, r, returnURL, http.StatusFound)
			return
		}
		page(http.StatusOK, "You are connected", "You can close this window and go back to Acorn.")
	})
}

// storeTokenSource gives the current access token, refreshes it when it
// expires, and saves refreshed tokens.
type storeTokenSource struct {
	svc    *Service
	connID string

	mu   sync.Mutex
	st   *OAuthState
	base oauth2.TokenSource
	bad  bool
}

func (s *Service) tokenSource(ctx context.Context, c Connection) (*storeTokenSource, error) {
	st, err := s.hooks.Tokens.LoadOAuth(ctx, c.ID)
	if err != nil {
		return nil, err
	}
	if st == nil || st.Token == nil {
		return nil, nil
	}
	rctx := context.WithValue(context.Background(), oauth2.HTTPClient, s.oauthHTTPClient())
	return &storeTokenSource{svc: s, connID: c.ID, st: st, base: oauthConfig(st).TokenSource(rctx, st.Token)}, nil
}

func (t *storeTokenSource) Token() (*oauth2.Token, error) {
	if t == nil {
		return nil, nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	tok, err := t.base.Token()
	if err != nil {
		return nil, err
	}
	if t.st.Token == nil || tok.AccessToken != t.st.Token.AccessToken {
		st := *t.st
		st.Token = tok
		t.st = &st
		if err := t.svc.hooks.Tokens.SaveOAuth(context.Background(), t.connID, &st); err != nil {
			t.svc.logf("connection %s: saving refreshed token failed: %v", t.connID, err)
		}
	}
	return tok, nil
}

// invalid is called on a 401 with a token: it was revoked or expired early.
func (t *storeTokenSource) invalid() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.st.Local == t3LocalMarker {
		// T3 Code keys cannot be refreshed: sign in again on the next connect.
		t.svc.markT3Stale(t.connID)
		return
	}
	if t.bad || t.st.Token == nil || t.st.Token.RefreshToken == "" {
		return
	}
	// Try one refresh: mark the token expired so the next Token() refreshes.
	t.bad = true
	tok := *t.st.Token
	tok.Expiry = time.Now().Add(-time.Minute)
	rctx := context.WithValue(context.Background(), oauth2.HTTPClient, t.svc.oauthHTTPClient())
	t.base = oauthConfig(t.st).TokenSource(rctx, &tok)
}
