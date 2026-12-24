package gateway

// T3 Code on the same machine as the Acorn server.
//
// T3 Code serves an MCP server at <origin>/mcp (origin from
// <T3 home>/userdata/server-runtime.json, usually http://127.0.0.1:3773).
// It accepts only keys from its own OAuth sign-in. That sign-in is approved
// either in a browser that is signed in to T3 Code, or with a one-time
// pairing code (the way T3 Code links its own environments). The Acorn
// server runs on the same machine as the same user, so it makes such a code
// with the t3 command line and signs in by itself:
//
//  1. register Acorn as a client (dynamic client registration),
//  2. `t3 auth pairing create` makes a one-time code (valid two minutes),
//  3. POST /oauth/mcp/decision approves the authorization with that code,
//  4. the code from the answer is exchanged for a key (PKCE).
//
// Keys last 30 days and cannot be refreshed, so the gateway signs in again
// a day before a key ends, after T3 Code refused the key (revoked in T3 Code
// settings) or when the access level changed, and revokes the key it replaces. T3 Connect is not used.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/oauthex"
	"golang.org/x/oauth2"
)

const (
	// t3LocalMarker marks OAuthState made by the local T3 Code sign-in.
	t3LocalMarker = "t3-local"
	// t3Redirect is the return address Acorn registers. The answer is
	// read from the decision response; nothing listens there.
	t3Redirect = "http://127.0.0.1/acorn/t3-signin"
	// t3RenewBefore is how long before a key ends a new one is made.
	t3RenewBefore = 24 * time.Hour
	// T3DefaultAccess is the access level when Options.T3Access is empty:
	// threads that bots start in T3 Code ask for approval there before
	// they edit files or run commands (T3 Code's own default for links).
	T3DefaultAccess = "approval-required"
)

// t3MinResign is the shortest time between two sign-ins of one connection
// after T3 Code refused a key (no loop of new sessions). A variable for tests.
var t3MinResign = time.Minute

// T3Accesses are the access levels T3 Code knows, from least to most.
var T3Accesses = []string{"read-only", "approval-required", "auto-accept-edits", "auto", "full-access"}

type t3Runtime struct {
	Port          int    `json:"port"`
	Origin        string `json:"origin"`
	ServerVersion string `json:"serverVersion"`
}

// t3Home is T3 Code's data folder ("" when switched off).
func (s *Service) t3Home() string {
	h := s.opts.T3Home
	switch h {
	case "-":
		return ""
	case "":
		if v := os.Getenv("T3CODE_HOME"); v != "" {
			return v
		}
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		return filepath.Join(home, ".t3")
	}
	return h
}

func (s *Service) t3Runtime() (*t3Runtime, error) {
	home := s.t3Home()
	if home == "" {
		return nil, errors.New("T3 Code lookup is off")
	}
	b, err := os.ReadFile(filepath.Join(home, "userdata", "server-runtime.json"))
	if err != nil {
		return nil, err
	}
	var rt t3Runtime
	if err := json.Unmarshal(b, &rt); err != nil {
		return nil, err
	}
	if rt.Origin == "" && rt.Port > 0 {
		rt.Origin = "http://127.0.0.1:" + strconv.Itoa(rt.Port)
	}
	u, err := url.Parse(rt.Origin)
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("T3 Code runtime file has no address")
	}
	if rt.Port == 0 {
		rt.Port, _ = strconv.Atoi(u.Port())
	}
	return &rt, nil
}

// IsLocalT3 reports whether c is the MCP server of T3 Code on this machine
// (a loopback URL on T3 Code's port with the path /mcp) and has no
// Authorization header of its own.
func (s *Service) IsLocalT3(c Connection) bool {
	if c.Transport == "stdio" || c.URL == "" {
		return false
	}
	for _, h := range c.Headers {
		if strings.EqualFold(h.Name, "Authorization") {
			return false
		}
	}
	u, err := url.Parse(c.URL)
	if err != nil || u.Scheme != "http" || strings.TrimRight(u.Path, "/") != "/mcp" {
		return false
	}
	ip := net.ParseIP(u.Hostname())
	if u.Hostname() != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return false
	}
	rt, err := s.t3Runtime()
	if err != nil {
		return false
	}
	return u.Port() == strconv.Itoa(rt.Port)
}

// T3Template is the catalog entry for T3 Code on this machine, or nil when
// T3 Code is not installed here.
func (s *Service) T3Template() *ConnectionTemplate {
	rt, err := s.t3Runtime()
	if err != nil {
		return nil
	}
	return &ConnectionTemplate{
		ID: "t3code", Name: "T3 Code",
		Description: "T3 Code on this server: bots can start, read and steer its threads and use its projects, pull requests and issues. Acorn signs in to it by itself and renews the key; T3 Connect is not used.",
		Transport:   "http", URL: strings.TrimRight(rt.Origin, "/") + "/mcp", Auth: "none",
		Needs:    []Requirement{},
		Requires: []string{"T3 Code running on the same machine and user as the Acorn server"},
		DocsURL:  "https://t3.codes",
		Verified: "2026-12-18: T3 Code 0.1.16; pairing-code approval at /oauth/mcp/decision, keys last 30 days without refresh",
	}
}

func (s *Service) t3Access() string {
	for _, a := range T3Accesses {
		if a == s.opts.T3Access {
			return a
		}
	}
	return T3DefaultAccess
}

// markT3Stale notes that T3 Code refused the key of a connection, so the
// next connect signs in again.
func (s *Service) markT3Stale(connID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.t3Stale == nil {
		s.t3Stale = map[string]bool{}
	}
	s.t3Stale[connID] = true
}

// ensureT3Key makes sure a local T3 Code connection has a usable key. It
// is called while the upstream is locked, so sign-ins of one connection do
// not run at the same time.
func (s *Service) ensureT3Key(ctx context.Context, c Connection) error {
	if s.hooks.Tokens == nil {
		return errors.New("gateway: no token store")
	}
	prev, err := s.hooks.Tokens.LoadOAuth(ctx, c.ID)
	if err != nil {
		return err
	}
	s.mu.Lock()
	stale := s.t3Stale[c.ID]
	last := s.t3Signed[c.ID]
	s.mu.Unlock()
	usable := prev != nil && prev.Local == t3LocalMarker && prev.Token != nil && prev.Token.AccessToken != "" &&
		(prev.Token.Expiry.IsZero() || time.Until(prev.Token.Expiry) > t3RenewBefore)
	// A key keeps the access level it was made with: a changed level needs a new key.
	if usable {
		had := prev.Access
		if had == "" {
			had = T3DefaultAccess
		}
		usable = had == s.t3Access()
	}
	if usable && !stale {
		return nil
	}
	if usable && stale && time.Since(last) < t3MinResign {
		return &HumanError{State: "error", Message: "T3 Code refused Acorn's new key.",
			Hint: "Check Settings › Sharing & access in T3 Code, then press Test again in a minute."}
	}
	return s.signInLocalT3(ctx, c, prev)
}

// signInLocalT3 runs T3 Code's sign-in with a pairing code and stores the key.
func (s *Service) signInLocalT3(ctx context.Context, c Connection, prev *OAuthState) error {
	notReached := func(err error) error {
		msg := err.Error()
		var he *HumanError
		if errors.As(err, &he) {
			msg = he.Message
		}
		return &HumanError{State: "error", Err: err, Message: "T3 Code on this server could not be reached: " + strings.TrimSuffix(msg, ".") + ".",
			Hint: "Check that T3 Code is running (t3 status), then press Test again."}
	}
	d, err := s.Discover(ctx, c)
	if err != nil {
		return notReached(err)
	}
	asm := d.AuthServer
	if asm.AuthorizationEndpoint == "" || !strings.HasSuffix(asm.AuthorizationEndpoint, "/authorize") {
		return &HumanError{State: "error", Message: "This T3 Code version signs in differently than Acorn expects.", Hint: "Update Acorn or T3 Code."}
	}
	decisionURL := strings.TrimSuffix(asm.AuthorizationEndpoint, "/authorize") + "/decision"
	hc := s.oauthHTTPClient()

	st := OAuthState{
		Issuer: asm.Issuer, AuthURL: asm.AuthorizationEndpoint, TokenURL: asm.TokenEndpoint,
		RegistrationURL: asm.RegistrationEndpoint, RedirectURL: t3Redirect, Resource: d.Resource,
		TokenAuthMethod: "none", Local: t3LocalMarker, Access: s.t3Access(),
	}
	if prev != nil && prev.Local == t3LocalMarker && prev.ClientID != "" && prev.Issuer == asm.Issuer && prev.RedirectURL == t3Redirect {
		st.ClientID = prev.ClientID
	} else {
		if asm.RegistrationEndpoint == "" {
			return &HumanError{State: "error", Message: "T3 Code does not let Acorn register.", Hint: "Update T3 Code."}
		}
		reg, err := oauthex.RegisterClient(ctx, asm.RegistrationEndpoint, &oauthex.ClientRegistrationMetadata{
			RedirectURIs: []string{t3Redirect}, TokenEndpointAuthMethod: "none",
			GrantTypes: []string{"authorization_code"}, ResponseTypes: []string{"code"}, ClientName: s.opts.ClientName,
		}, hc)
		if err != nil {
			return &HumanError{State: "error", Err: err, Message: "T3 Code refused to register Acorn: " + err.Error() + ".", Hint: "Update T3 Code or Acorn."}
		}
		st.ClientID = reg.ClientID
	}

	code, err := s.t3PairingCode(ctx)
	if err != nil {
		return err
	}

	verifier := oauth2.GenerateVerifier()
	state := randomString(16)
	body, _ := json.Marshal(map[string]any{
		"authorization": map[string]any{
			"response_type": "code", "client_id": st.ClientID, "redirect_uri": t3Redirect,
			"code_challenge": oauth2.S256ChallengeFromVerifier(verifier), "code_challenge_method": "S256",
			"state": state, "resource": d.Resource,
		},
		"decision": map[string]any{"_tag": "pairing-code", "access": s.t3Access(), "code": code},
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, decisionURL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := hc.Do(req)
	if err != nil {
		return notReached(err)
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	resp.Body.Close()
	var ans struct {
		RedirectTo string `json:"redirectTo"`
		Message    string `json:"message"`
	}
	json.Unmarshal(raw, &ans)
	if resp.StatusCode != http.StatusOK || ans.RedirectTo == "" {
		msg := ans.Message
		if msg == "" {
			msg = fmt.Sprintf("status %d", resp.StatusCode)
		}
		return &HumanError{State: "error", Message: "T3 Code did not approve Acorn: " + msg + ".", Hint: "Press Test to try again."}
	}
	back, err := url.Parse(ans.RedirectTo)
	if err != nil {
		return &HumanError{State: "error", Err: err, Message: "T3 Code answered the sign-in in a way Acorn cannot read.", Hint: "Update Acorn or T3 Code."}
	}
	q := back.Query()
	if e := q.Get("error"); e != "" {
		desc := q.Get("error_description")
		if desc == "" {
			desc = e
		}
		return &HumanError{State: "error", Message: "T3 Code did not approve Acorn: " + desc + ".", Hint: "Press Test to try again."}
	}
	if q.Get("state") != state || (q.Get("iss") != "" && strings.TrimRight(q.Get("iss"), "/") != strings.TrimRight(asm.Issuer, "/")) || q.Get("code") == "" {
		return &HumanError{State: "error", Message: "T3 Code's sign-in answer did not match the request.", Hint: "Press Test to try again."}
	}

	xctx := context.WithValue(ctx, oauth2.HTTPClient, hc)
	tok, err := oauthConfig(&st).Exchange(xctx, q.Get("code"), oauth2.VerifierOption(verifier), oauth2.SetAuthURLParam("resource", d.Resource))
	if err != nil {
		return &HumanError{State: "error", Err: err, Message: "T3 Code's sign-in code could not be exchanged for a key: " + err.Error() + ".", Hint: "Press Test to try again."}
	}
	st.Token = tok
	if err := s.hooks.Tokens.SaveOAuth(ctx, c.ID, &st); err != nil {
		return err
	}
	s.mu.Lock()
	delete(s.t3Stale, c.ID)
	if s.t3Signed == nil {
		s.t3Signed = map[string]time.Time{}
	}
	s.t3Signed[c.ID] = time.Now()
	s.mu.Unlock()
	s.logf("connection %s: signed in to T3 Code (%s access)", c.ID, s.t3Access())

	// The old key would stay valid in T3 Code until it ends: revoke it.
	if prev != nil && prev.Token != nil && prev.Token.AccessToken != tok.AccessToken {
		s.revokeT3Key(ctx, asm.RevocationEndpoint, prev.Token.AccessToken)
	}
	return nil
}

func (s *Service) revokeT3Key(ctx context.Context, endpoint, key string) {
	if endpoint == "" || key == "" {
		return
	}
	form := url.Values{"token": {key}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if resp, err := s.oauthHTTPClient().Do(req); err == nil {
		resp.Body.Close()
	} else {
		s.logf("revoking a T3 Code key failed: %v", err)
	}
}

// ReleaseLocalT3 revokes the key of a local T3 Code connection that is being
// deleted, so it disappears from T3 Code's authorized clients at once.
func (s *Service) ReleaseLocalT3(ctx context.Context, c Connection) {
	s.Invalidate(c.ID)
	if s.hooks.Tokens == nil || !s.IsLocalT3(c) {
		return
	}
	st, err := s.hooks.Tokens.LoadOAuth(ctx, c.ID)
	if err != nil || st == nil || st.Local != t3LocalMarker || st.Token == nil {
		return
	}
	endpoint := strings.TrimSuffix(st.TokenURL, "/token") + "/revoke"
	if d, err := s.Discover(ctx, c); err == nil && d.AuthServer.RevocationEndpoint != "" {
		endpoint = d.AuthServer.RevocationEndpoint
	}
	s.revokeT3Key(ctx, endpoint, st.Token.AccessToken)
	s.hooks.Tokens.DeleteOAuth(ctx, c.ID)
}

// t3Command finds the t3 program of the running T3 Code version.
func (s *Service) t3Command() (string, error) {
	if s.opts.T3Command != "" {
		return s.opts.T3Command, nil
	}
	if rt, err := s.t3Runtime(); err == nil && rt.ServerVersion != "" {
		p := filepath.Join(s.t3Home(), "runtime", "versions", rt.ServerVersion, "t3")
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
			return p, nil
		}
	}
	return exec.LookPath("t3")
}

// t3Scopes are the scopes a pairing code needs to approve an access level.
// T3 Code refuses a code with fewer (its mcpClientScopes, 0.1.17).
func t3Scopes(access string) []string {
	scopes := []string{"orchestration:read", "orchestration:operate"}
	if access == "full-access" {
		scopes = append(scopes, "settings:write", "source-control:write")
	}
	return scopes
}

// t3PairingCode makes a one-time T3 Code pairing code for MCP access.
func (s *Service) t3PairingCode(ctx context.Context) (string, error) {
	bin, err := s.t3Command()
	if err != nil {
		return "", &HumanError{State: "error", Err: err, Message: "The t3 program was not found on the server.", Hint: "Install T3 Code on the server for the user that runs Acorn."}
	}
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	args := []string{"auth", "pairing", "create", "--base-dir", s.t3Home()}
	for _, scope := range t3Scopes(s.t3Access()) {
		args = append(args, "--scope", scope)
	}
	cmd := exec.CommandContext(cctx, bin, append(args, "--ttl", "2m", "--label", "Acorn sign-in", "--json")...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		tail := strings.TrimSpace(stderr.String())
		if len(tail) > 300 {
			tail = tail[len(tail)-300:]
		}
		return "", &HumanError{State: "error", Err: err, Message: "T3 Code could not make a pairing code: " + strings.TrimSpace(err.Error()+" "+tail) + ".",
			Hint: "Check that T3 Code runs on this server (t3 status)."}
	}
	var p struct {
		Credential string `json:"credential"`
	}
	if err := json.Unmarshal(out, &p); err != nil || p.Credential == "" {
		return "", &HumanError{State: "error", Message: "T3 Code's pairing code could not be read.", Hint: "Update Acorn or T3 Code."}
	}
	return p.Credential, nil
}
