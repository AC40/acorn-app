package gateway

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"html/template"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/oauthex"
	"golang.org/x/oauth2"

	"acorn/internal/domain"
)

// CallbackPath is where the authorization server sends the browser back.
const CallbackPath = "/oauth/callback"

const pendingTTL = 15 * time.Minute

type pendingAuth struct {
	connID       string
	verifier     string
	state        *OAuthState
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

// signInHTTP makes the requests to sign-in servers.
var signInHTTP = &http.Client{Timeout: 30 * time.Second}

// RedirectURL is the OAuth redirect URI registered for this server.
func (s *Service) RedirectURL() string {
	return strings.TrimRight(s.opts.PublicURL, "/") + CallbackPath
}

// Discover runs OAuth discovery for a remote connection: it probes the MCP
// URL for a WWW-Authenticate challenge, reads the protected resource
// metadata (RFC 9728) and the authorization server metadata (RFC 8414 or
// OpenID discovery).
func (s *Service) Discover(ctx context.Context, c domain.Connection) (*Discovery, error) {
	address := domain.Deref(c.URL)
	if address == "" {
		return nil, &HumanError{State: "error", Message: "Only connections with a URL can sign in."}
	}
	var metaURL string
	var chScopes []string
	for _, ch := range probe(ctx, address) {
		if strings.EqualFold(ch.Scheme, "bearer") {
			if v := ch.Params["resource_metadata"]; v != "" {
				metaURL = v
			}
			if v := ch.Params["scope"]; v != "" {
				chScopes = strings.Fields(v)
			}
		}
	}
	d := &Discovery{Resource: address}
	for _, cand := range prmCandidates(metaURL, address) {
		prm, err := oauthex.GetProtectedResourceMetadata(ctx, cand[0], cand[1], signInHTTP)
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
		u, err := url.Parse(address)
		if err != nil {
			return nil, err
		}
		issuer = u.Scheme + "://" + u.Host
	}
	asm, err := auth.GetAuthServerMetadata(ctx, issuer, signInHTTP)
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
func probe(ctx context.Context, address string) []oauthex.Challenge {
	body := []byte(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"acorn","version":"probe"}}}`)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, address, bytes.NewReader(body))
	if err != nil {
		return nil
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	resp, err := signInHTTP.Do(req)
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
// URL with PKCE for the client app to open. loopback is the
// http://127.0.0.1:port/… address of an app that can receive the sign-in
// itself, "" when it has none (see redirectFor). The sign-in that a
// connection has stays as it is until the new one is complete.
func (s *Service) StartOAuth(ctx context.Context, c domain.Connection, loopback string) (*OAuthStart, error) {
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
	prev, err := s.hooks.Tokens.LoadOAuth(ctx, c.ID)
	if err != nil {
		return nil, err
	}
	asm := d.AuthServer
	method := "none"
	if ms := asm.TokenEndpointAuthMethodsSupported; len(ms) > 0 && !slices.Contains(ms, method) {
		method = "client_secret_post"
		if !slices.Contains(ms, method) {
			method = "client_secret_basic"
		}
	}
	st, err := clientFor(ctx, asm, &oauthex.ClientRegistrationMetadata{
		RedirectURIs:            []string{redirect},
		TokenEndpointAuthMethod: method,
		GrantTypes:              []string{"authorization_code", "refresh_token"},
		ResponseTypes:           []string{"code"},
		ClientName:              clientName,
		Scope:                   strings.Join(d.Scopes, " "),
	}, append(s.pendingStates(c.ID), prev)...)
	switch {
	case errors.Is(err, errNoRegistration):
		return nil, &HumanError{State: "error", Message: "This server does not let apps register for sign-in on their own.",
			Hint: "Use an API key: add a header named Authorization in the connection settings."}
	case err != nil && via == "server" && strings.HasPrefix(strings.ToLower(redirect), "http://"):
		return nil, &HumanError{State: "error", Err: err,
			Message: "This service only lets you sign in through an https address or through the app on your own device, and this Acorn server is reached over plain http.",
			Hint:    "Update the Acorn app and sign in again: a current app receives the sign-in itself. Or give the server an https address and set it as the public URL."}
	case err != nil:
		return nil, &HumanError{State: "error", Err: err, Message: "Acorn could not register with the sign-in server: " + err.Error() + ".",
			Hint: "Try again. If it keeps failing, use an API key: add a header named Authorization in the connection settings."}
	}
	st.Resource, st.Scopes = d.Resource, d.Scopes

	verifier := oauth2.GenerateVerifier()
	state := randomString(24)
	authURL := oauthConfig(st).AuthCodeURL(state, oauth2.S256ChallengeOption(verifier), oauth2.SetAuthURLParam("resource", st.Resource))

	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	maps.DeleteFunc(s.pending, func(_ string, p *pendingAuth) bool { return now.Sub(p.created) > pendingTTL })
	s.pending[state] = &pendingAuth{connID: c.ID, verifier: verifier, state: st, issSupported: asm.AuthorizationResponseIssParameterSupported, created: now}
	return &OAuthStart{URL: authURL, State: state, Callback: via}, nil
}

// pendingStates are the sign-ins of a connection that were started. Their
// registration serves again when the user starts once more.
func (s *Service) pendingStates(connID string) []*OAuthState {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []*OAuthState
	for _, p := range s.pending {
		if p.connID == connID {
			out = append(out, p.state)
		}
	}
	return out
}

var errNoRegistration = errors.New("the sign-in server does not take registrations")

// clientFor returns Acorn's registration at a sign-in server as a state
// without a token: the one that a known state (nil is skipped) was made
// with, or a new one.
func clientFor(ctx context.Context, asm *oauthex.AuthServerMeta, meta *oauthex.ClientRegistrationMetadata, known ...*OAuthState) (*OAuthState, error) {
	st := &OAuthState{Issuer: asm.Issuer, AuthURL: asm.AuthorizationEndpoint, TokenURL: asm.TokenEndpoint,
		RegistrationURL: asm.RegistrationEndpoint, RedirectURL: meta.RedirectURIs[0], TokenAuthMethod: meta.TokenEndpointAuthMethod}
	for _, k := range known {
		if k != nil && k.ClientID != "" && k.Issuer == st.Issuer && k.RedirectURL == st.RedirectURL {
			st.ClientID, st.ClientSecret, st.TokenAuthMethod = k.ClientID, k.ClientSecret, k.TokenAuthMethod
			return st, nil
		}
	}
	if asm.RegistrationEndpoint == "" {
		return nil, errNoRegistration
	}
	reg, err := oauthex.RegisterClient(ctx, asm.RegistrationEndpoint, meta, signInHTTP)
	if err != nil {
		return nil, err
	}
	st.ClientID, st.ClientSecret = reg.ClientID, reg.ClientSecret
	if reg.TokenEndpointAuthMethod != "" {
		st.TokenAuthMethod = reg.TokenEndpointAuthMethod
	}
	return st, nil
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

// FinishOAuth takes the answer of the sign-in server (the query of the
// callback: state, code, iss, or error and error_description), exchanges the
// code for a token, stores it and reports the connection as signed in. The
// server's own callback page and client apps that received the answer on
// their loopback address both end here. The connection id is returned when
// the flow is known, also with an error.
func (s *Service) FinishOAuth(ctx context.Context, q url.Values) (string, error) {
	s.mu.Lock()
	p := s.pending[q.Get("state")]
	delete(s.pending, q.Get("state"))
	s.mu.Unlock()
	if p == nil {
		p = &pendingAuth{}
	}
	if desc := cmp.Or(q.Get("error_description"), q.Get("error")); q.Get("error") != "" {
		return p.connID, &HumanError{State: "error", Message: "Sign-in was not completed. The service said: " + desc + ".", Hint: "Try again in Acorn."}
	}
	if time.Since(p.created) > pendingTTL {
		return p.connID, &HumanError{State: "error", Message: "This sign-in link is old or was already used.", Hint: "Start the sign-in again from the app."}
	}
	// RFC 9207: the issuer in the response must match.
	iss := q.Get("iss")
	if iss != "" && strings.TrimRight(iss, "/") != strings.TrimRight(p.state.Issuer, "/") {
		return p.connID, &HumanError{State: "error", Message: "The sign-in answer came from an unexpected server.", Hint: "Start the sign-in again."}
	}
	if iss == "" && p.issSupported {
		return p.connID, &HumanError{State: "error", Message: "The sign-in answer did not say which server sent it.", Hint: "Start the sign-in again."}
	}
	if err := exchange(ctx, p.state, q.Get("code"), p.verifier); err != nil {
		return p.connID, &HumanError{State: "error", Err: err, Message: "The sign-in code could not be exchanged for a token: " + err.Error() + ".", Hint: "Start the sign-in again."}
	}
	if err := s.hooks.Tokens.SaveOAuth(ctx, p.connID, p.state); err != nil {
		return p.connID, err
	}
	s.Invalidate(p.connID) // the next use connects with the new token
	// First the status: the calls that waited for the sign-in go on with
	// OnSignedIn, and what they report is newer.
	s.tell(p.connID, Status{State: "unknown", Auth: "oauth", Hint: "Signed in. Testing the connection."})
	go s.hooks.OnSignedIn(p.connID)
	return p.connID, nil
}

// exchange gets the token for the code of a sign-in.
func exchange(ctx context.Context, st *OAuthState, code, verifier string) (err error) {
	ctx = context.WithValue(ctx, oauth2.HTTPClient, signInHTTP)
	st.Token, err = oauthConfig(st).Exchange(ctx, code, oauth2.VerifierOption(verifier), oauth2.SetAuthURLParam("resource", st.Resource))
	return err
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

// storeTokenSource gives the token of a connection, renews it when it
// expired or was refused, and saves the new one.
type storeTokenSource struct {
	svc    *Service
	connID string

	mu sync.Mutex
	st *OAuthState
}

func (t *storeTokenSource) current() (string, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.st.Token.Valid() {
		return t.st.Token.AccessToken, nil
	}
	return t.refresh()
}

// renew returns another token than the one the server refused.
func (t *storeTokenSource) renew(refused string) (string, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.st.Token.AccessToken != refused {
		return t.st.Token.AccessToken, nil // another request renewed it
	}
	return t.refresh()
}

// refresh gives errUnauthorized when only a new sign-in helps. The caller
// holds mu.
func (t *storeTokenSource) refresh() (string, error) {
	if t.st.Local == t3LocalMarker {
		// These keys cannot be renewed: the next connect signs in again.
		t.svc.markT3Stale(t.connID)
		return "", errUnauthorized
	}
	old := *t.st.Token
	if old.RefreshToken == "" {
		return "", errUnauthorized
	}
	old.Expiry = time.Now().Add(-time.Minute)
	ctx := context.WithValue(context.Background(), oauth2.HTTPClient, signInHTTP)
	tok, err := oauthConfig(t.st).TokenSource(ctx, &old).Token()
	if err != nil {
		t.svc.log.Warn("the sign-in of a connection could not be renewed", "connection", t.connID, "error", err)
		var re *oauth2.RetrieveError
		if errors.As(err, &re) && re.Response.StatusCode/100 == 4 && re.Response.StatusCode != http.StatusTooManyRequests {
			return "", errUnauthorized
		}
		return "", &HumanError{State: "error", Err: err, Message: "The sign-in server could not be reached, so the sign-in could not be renewed.", Hint: "Try again later."}
	}
	st := *t.st
	st.Token = tok
	t.st = &st
	if err := t.svc.hooks.Tokens.SaveOAuth(context.Background(), t.connID, &st); err != nil {
		t.svc.log.Warn("the renewed sign-in of a connection could not be saved", "connection", t.connID, "error", err)
	}
	return tok.AccessToken, nil
}
