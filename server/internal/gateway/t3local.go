package gateway

import (
	"bytes"
	"cmp"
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
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/oauthex"
	"golang.org/x/oauth2"

	"acorn/internal/domain"
)

const (
	t3LocalMarker   = "t3-local"
	t3Redirect      = "http://127.0.0.1/acorn/t3-signin"
	t3RenewBefore   = 24 * time.Hour
	t3DefaultAccess = "approval-required"
)

var t3Accesses = []string{"read-only", "approval-required", "auto-accept-edits", "auto", "full-access"}

type t3Runtime struct {
	Port          int    `json:"port"`
	Origin        string `json:"origin"`
	ServerVersion string `json:"serverVersion"`
}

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

func (s *Service) IsLocalT3(c domain.Connection) bool {
	if hasAuthorization(c) {
		return false
	}
	u, err := url.Parse(domain.Deref(c.URL))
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

func (s *Service) t3Template() *domain.ConnectionTemplate {
	rt, err := s.t3Runtime()
	if err != nil {
		return nil
	}
	return &domain.ConnectionTemplate{
		ID: "t3code", Name: "T3 Code",
		Description: "T3 Code on this server: bots can start, read and steer its threads and use its projects, pull requests and issues. Acorn signs in to it by itself and renews the key; T3 Connect is not used.",
		Input:       domain.ConnectionInput{Name: "T3 Code", Transport: "http", URL: domain.Ptr(strings.TrimRight(rt.Origin, "/") + "/mcp")},
		Auth:        "none", Secrets: []string{}, Needs: []domain.TemplateNeed{}, DocsURL: domain.Ptr("https://t3.codes"),
	}
}

func (s *Service) t3Access() string {
	if slices.Contains(t3Accesses, s.opts.T3Access) {
		return s.opts.T3Access
	}
	return t3DefaultAccess
}

func (s *Service) markT3Stale(connID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.t3Stale[connID] = true
}

func (s *Service) ensureT3Key(ctx context.Context, c domain.Connection) error {
	prev, err := s.hooks.Tokens.LoadOAuth(ctx, c.ID)
	if err != nil {
		return err
	}
	s.mu.Lock()
	stale := s.t3Stale[c.ID]
	last := s.t3Signed[c.ID]
	s.mu.Unlock()
	usable := prev != nil && prev.Local == t3LocalMarker && prev.madeFor(domain.Deref(c.URL)) && prev.Access == s.t3Access() &&
		prev.Token != nil && prev.Token.AccessToken != "" &&
		(prev.Token.Expiry.IsZero() || time.Until(prev.Token.Expiry) > t3RenewBefore)
	if usable && !stale {
		return nil
	}
	if usable && stale && time.Since(last) < s.t3Wait {
		return &HumanError{State: "error", Message: "T3 Code refused Acorn's new key.",
			Hint: "Check Settings › Sharing & access in T3 Code, then press Test again in a minute."}
	}
	return s.signInLocalT3(ctx, c, prev)
}

func t3NotReached(err error) error {
	msg := err.Error()
	var he *HumanError
	if errors.As(err, &he) {
		msg = he.Message
	}
	return &HumanError{State: "error", Err: err, Message: "T3 Code on this server could not be reached: " + strings.TrimSuffix(msg, ".") + ".",
		Hint: "Check that T3 Code is running (t3 status), then press Test again."}
}

func (s *Service) signInLocalT3(ctx context.Context, c domain.Connection, prev *OAuthState) error {
	d, err := s.Discover(ctx, c)
	if err != nil {
		return t3NotReached(err)
	}
	st, err := clientFor(ctx, d.AuthServer, &oauthex.ClientRegistrationMetadata{
		RedirectURIs: []string{t3Redirect}, TokenEndpointAuthMethod: "none",
		GrantTypes: []string{"authorization_code"}, ResponseTypes: []string{"code"}, ClientName: clientName,
	}, prev)
	if err != nil {
		return &HumanError{State: "error", Err: err, Message: "T3 Code refused to register Acorn: " + err.Error() + ".", Hint: "Update T3 Code or Acorn."}
	}
	st.Resource, st.Local, st.Access = d.Resource, t3LocalMarker, s.t3Access()

	verifier := oauth2.GenerateVerifier()
	code, err := s.t3Decide(ctx, st, verifier)
	if err != nil {
		return err
	}
	if err := exchange(ctx, st, code, verifier); err != nil {
		return &HumanError{State: "error", Err: err, Message: "T3 Code's sign-in code could not be exchanged for a key: " + err.Error() + ".", Hint: "Press Test to try again."}
	}
	if err := s.hooks.Tokens.SaveOAuth(ctx, c.ID, st); err != nil {
		return err
	}
	s.mu.Lock()
	delete(s.t3Stale, c.ID)
	s.t3Signed[c.ID] = time.Now()
	s.mu.Unlock()
	s.log.Info("signed in to T3 Code", "connection", c.ID, "access", st.Access)

	if prev != nil && prev.Local == t3LocalMarker && prev.Token != nil && prev.Token.AccessToken != st.Token.AccessToken {
		s.revokeT3Key(ctx, d.AuthServer.RevocationEndpoint, prev.Token.AccessToken)
	}
	return nil
}

type t3Decision struct {
	Authorization struct {
		ResponseType        string `json:"response_type"`
		ClientID            string `json:"client_id"`
		RedirectURI         string `json:"redirect_uri"`
		CodeChallenge       string `json:"code_challenge"`
		CodeChallengeMethod string `json:"code_challenge_method"`
		State               string `json:"state"`
		Resource            string `json:"resource"`
	} `json:"authorization"`
	Decision struct {
		Tag    string `json:"_tag"`
		Access string `json:"access"`
		Code   string `json:"code"`
	} `json:"decision"`
}

func (s *Service) t3Decide(ctx context.Context, st *OAuthState, verifier string) (string, error) {
	base, ok := strings.CutSuffix(st.AuthURL, "/authorize")
	if !ok {
		return "", &HumanError{State: "error", Message: "This T3 Code version signs in differently than Acorn expects.", Hint: "Update Acorn or T3 Code."}
	}
	pairing, err := s.t3PairingCode(ctx)
	if err != nil {
		return "", err
	}
	var in t3Decision
	a, d := &in.Authorization, &in.Decision
	a.ResponseType, a.ClientID, a.RedirectURI, a.Resource = "code", st.ClientID, st.RedirectURL, st.Resource
	a.CodeChallenge, a.CodeChallengeMethod, a.State = oauth2.S256ChallengeFromVerifier(verifier), "S256", randomString(16)
	d.Tag, d.Access, d.Code = "pairing-code", st.Access, pairing
	body, _ := json.Marshal(in)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/decision", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := signInHTTP.Do(req)
	if err != nil {
		return "", t3NotReached(err)
	}
	defer resp.Body.Close()
	var ans struct {
		RedirectTo string `json:"redirectTo"`
		Message    string `json:"message"`
	}
	json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&ans)
	notApproved := func(why string) error {
		return &HumanError{State: "error", Message: "T3 Code did not approve Acorn: " + why + ".", Hint: "Press Test to try again."}
	}
	if resp.StatusCode != http.StatusOK || ans.RedirectTo == "" {
		return "", notApproved(cmp.Or(ans.Message, fmt.Sprintf("status %d", resp.StatusCode)))
	}
	back, err := url.Parse(ans.RedirectTo)
	if err != nil {
		return "", &HumanError{State: "error", Err: err, Message: "T3 Code answered the sign-in in a way Acorn cannot read.", Hint: "Update Acorn or T3 Code."}
	}
	q := back.Query()
	if e := q.Get("error"); e != "" {
		return "", notApproved(cmp.Or(q.Get("error_description"), e))
	}
	iss := q.Get("iss")
	if q.Get("state") != a.State || q.Get("code") == "" || (iss != "" && strings.TrimRight(iss, "/") != strings.TrimRight(st.Issuer, "/")) {
		return "", &HumanError{State: "error", Message: "T3 Code's sign-in answer did not match the request.", Hint: "Press Test to try again."}
	}
	return q.Get("code"), nil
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
	if resp, err := signInHTTP.Do(req); err == nil {
		resp.Body.Close()
	} else {
		s.log.Warn("an old T3 Code key could not be revoked", "error", err)
	}
}

func (s *Service) ReleaseLocalT3(ctx context.Context, c domain.Connection) {
	s.Invalidate(c.ID)
	if !s.IsLocalT3(c) {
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

func t3Scopes(access string) []string {
	scopes := []string{"orchestration:read", "orchestration:operate"}
	if access == "full-access" {
		scopes = append(scopes, "settings:write", "source-control:write")
	}
	return scopes
}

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
