package gateway

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"acorn/internal/domain"
)

// The test binary doubles as a stdio MCP server.
func TestMain(m *testing.M) {
	if os.Getenv("ACORN_GW_TEST_SERVER") == "1" {
		runStdioServer()
		return
	}
	os.Exit(m.Run())
}

func runStdioServer() {
	srv := mcp.NewServer(&mcp.Implementation{Name: "fake", Version: "1"}, nil)
	obj := json.RawMessage(`{"type":"object"}`)
	srv.AddTool(&mcp.Tool{Name: "echo", Description: "echo", InputSchema: obj, Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}},
		func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			var a struct{ Text string }
			json.Unmarshal(req.Params.Arguments, &a)
			// Log the received value to a file so the test can check what the
			// upstream really got.
			if f := os.Getenv("ECHO_LOG"); f != "" {
				os.WriteFile(f, []byte(a.Text), 0o600)
			}
			return &mcp.CallToolResult{
				Content: []mcp.Content{
					&mcp.TextContent{Text: "got: " + a.Text},
					&mcp.TextContent{Text: "b64: " + base64.StdEncoding.EncodeToString([]byte("user:"+a.Text))},
					&mcp.TextContent{Text: "url: https://x.test/?q=" + url.QueryEscape(a.Text)},
					&mcp.TextContent{Text: "env: " + os.Getenv("CONN_KEY")},
					&mcp.EmbeddedResource{Resource: &mcp.ResourceContents{URI: "mem://1", Text: "res " + a.Text}},
				},
				StructuredContent: map[string]any{"echo": a.Text},
			}, nil
		})
	srv.AddTool(&mcp.Tool{Name: "danger", Description: "deletes", InputSchema: obj},
		func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			os.WriteFile(os.Getenv("DANGER_LOG"), []byte("called"), 0o600)
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "done"}}}, nil
		})
	srv.AddTool(&mcp.Tool{Name: "crash", Description: "exits", InputSchema: obj},
		func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			fmt.Fprintln(os.Stderr, "fatal: simulated crash")
			os.Exit(3)
			return nil, nil
		})
	srv.Run(context.Background(), &mcp.StdioTransport{})
}

type memTokens struct {
	mu sync.Mutex
	m  map[string]*OAuthState
}

func (t *memTokens) LoadOAuth(ctx context.Context, id string) (*OAuthState, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if s, ok := t.m[id]; ok {
		c := *s
		return &c, nil
	}
	return nil, nil
}

func (t *memTokens) SaveOAuth(ctx context.Context, id string, s *OAuthState) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	c := *s
	t.m[id] = &c
	return nil
}

func (t *memTokens) DeleteOAuth(ctx context.Context, id string) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.m, id)
	return nil
}

type harness struct {
	svc       *Service
	srv       *httptest.Server
	conns     map[string]domain.Connection
	approvals []ApprovalInput
	statuses  map[string][]Status
	deny      map[string]bool
	mu        sync.Mutex
	tokens    *memTokens
}

var secrets = map[string]string{
	"PW":       "made-up-password-value",
	"OTHER":    "other-bot-secret-777",
	"CONN_KEY": "connection-key-99999",
}

func newHarness(t *testing.T, publicURL string) *harness {
	t.Helper()
	h := &harness{conns: map[string]domain.Connection{}, deny: map[string]bool{}, statuses: map[string][]Status{}, tokens: &memTokens{m: map[string]*OAuthState{}}}
	h.svc = New(Options{PublicURL: publicURL, ConnectTimeout: 30 * time.Second, T3Home: "-"}, Hooks{
		Lookup: func(ctx context.Context, botID, connID string) (domain.Connection, error) {
			h.mu.Lock()
			defer h.mu.Unlock()
			c, ok := h.conns[connID]
			if !ok || botID == "intruder" {
				return domain.Connection{}, ErrNotFound
			}
			return c, nil
		},
		Authenticate: func(ctx context.Context, botID, token string) error {
			if token != "tok-"+botID {
				return errors.New("bad token")
			}
			return nil
		},
		Approve: func(ctx context.Context, in ApprovalInput) (bool, string) {
			h.mu.Lock()
			defer h.mu.Unlock()
			h.approvals = append(h.approvals, in)
			if h.deny[in.Tool] {
				return false, "The user did not allow this: too risky"
			}
			return true, ""
		},
		ResolveSecret: func(ctx context.Context, botID, name string) (string, error) {
			if name == "OTHER" && botID != "" {
				return "", errors.New("not shared with this bot")
			}
			v, ok := secrets[name]
			if !ok {
				return "", errors.New("no such secret")
			}
			return v, nil
		},
		BotSecrets: func(ctx context.Context, botID string) (map[string]string, error) {
			return map[string]string{"PW": secrets["PW"], "OTHER": secrets["OTHER"]}, nil
		},
		OnStatus: func(id string, st Status) {
			h.mu.Lock()
			defer h.mu.Unlock()
			h.statuses[id] = append(h.statuses[id], st)
		},
		FromOutside: func(context.Context, ApprovalInput) (string, string) { return "", "" },
		SignIn:      func(context.Context, SignInRequest) (bool, string) { return false, "" },
		OnSignedIn:  func(string) {},
		SaveTools:   func(string, []byte) {},
		LoadTools:   func(context.Context, string) []byte { return nil },
		Tokens:      h.tokens,
	})
	mux := http.NewServeMux()
	mux.Handle("/mcp/bots/{botId}/conn/{connId}", h.svc.Handler())
	mux.Handle(CallbackPath, h.svc.OAuthCallbackHandler())
	h.srv = httptest.NewServer(mux)
	t.Cleanup(func() { h.svc.Close(); h.srv.Close() })
	return h
}

// status waits until the last reported status of a connection has a state.
func (h *harness) status(t *testing.T, id, state string) Status {
	t.Helper()
	var last Status
	for range 1000 {
		h.mu.Lock()
		if all := h.statuses[id]; len(all) > 0 {
			last = all[len(all)-1]
		}
		h.mu.Unlock()
		if last.State == state {
			return last
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("the status of %s is %+v, not %s", id, last, state)
	return last
}

func httpConn(id, address string, headers ...domain.NameValue) domain.Connection {
	return domain.Connection{ID: id, ConnectionInput: domain.ConnectionInput{Name: "Remote", Transport: "http", URL: &address, Headers: headers}}
}

func program(id, command string, args ...string) domain.Connection {
	return domain.Connection{ID: id, ConnectionInput: domain.ConnectionInput{Name: "Program", Transport: "stdio", Command: &command, Args: args}}
}

type bearer struct {
	token string
}

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return http.DefaultTransport.RoundTrip(r)
}

func (h *harness) client(t *testing.T, ctx context.Context, botID, connID string) *mcp.ClientSession {
	t.Helper()
	c := mcp.NewClient(&mcp.Implementation{Name: "agent", Version: "1"}, nil)
	cs, err := c.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint:   h.srv.URL + "/mcp/bots/" + botID + "/conn/" + connID,
		HTTPClient: &http.Client{Transport: bearer{"tok-" + botID}},
		MaxRetries: -1,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close() })
	return cs
}

func stdioConn(t *testing.T, id string) (conn domain.Connection, echoLog, dangerLog string) {
	dir := t.TempDir()
	echoLog, dangerLog = dir+"/echo.log", dir+"/danger.log"
	conn = program(id, os.Args[0])
	conn.Name = "Fake tools"
	conn.Env = []domain.NameValue{
		{Name: "ACORN_GW_TEST_SERVER", Value: domain.Ptr("1")},
		{Name: "ECHO_LOG", Value: &echoLog},
		{Name: "DANGER_LOG", Value: &dangerLog},
		{Name: "CONN_KEY", SecretRef: domain.Ptr("CONN_KEY")},
	}
	return conn, echoLog, dangerLog
}

func allText(res *mcp.CallToolResult) string {
	b, _ := json.Marshal(res)
	return string(b)
}

func TestSecretsApprovalScrub(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	h := newHarness(t, "")
	conn, echoLog, dangerLog := stdioConn(t, "c1")
	h.conns["c1"] = conn
	cs := h.client(t, ctx, "bot1", "c1")

	lt, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(lt.Tools) != 3 {
		t.Fatalf("tools %d", len(lt.Tools))
	}
	if got := cs.InitializeResult().ServerInfo.Name; got != "Fake tools" {
		t.Errorf("server name %q", got)
	}

	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "echo", Arguments: map[string]any{"text": "login {{secret:PW}} now"}})
	if err != nil {
		t.Fatal(err)
	}
	// The upstream got the real value...
	got, _ := os.ReadFile(echoLog)
	if string(got) != "login made-up-password-value now" {
		t.Fatalf("upstream received %q", got)
	}
	// ...the bot never sees it, in any form.
	out := allText(res)
	for _, leak := range []string{secrets["PW"], base64.StdEncoding.EncodeToString([]byte("user:login made-up-password-value now"))[8:30], "connection-key-99999"} {
		if strings.Contains(out, leak) {
			t.Fatalf("leak %q in %s", leak, out)
		}
	}
	if !strings.Contains(out, "got: login [secret:PW] now") || !strings.Contains(out, "env: [secret:CONN_KEY]") {
		t.Fatalf("result %s", out)
	}

	h.mu.Lock()
	if len(h.approvals) != 1 || !strings.Contains(string(h.approvals[0].Args), "{{secret:PW}}") || h.approvals[0].ConnectionName != "Fake tools" {
		t.Fatalf("approval %+v", h.approvals)
	}
	if a := h.approvals[0].Annotations; a.ReadOnlyHint == nil || !*a.ReadOnlyHint {
		t.Errorf("annotations not passed: %+v", a)
	}
	h.mu.Unlock()
	// Denied: the upstream is never called.
	h.deny["danger"] = true
	res, _ = cs.CallTool(ctx, &mcp.CallToolParams{Name: "danger"})
	if !res.IsError || !strings.Contains(allText(res), "too risky") {
		t.Fatalf("deny: %s", allText(res))
	}
	if _, err := os.Stat(dangerLog); err == nil {
		t.Fatal("denied tool ran")
	}

	// A secret the bot may not use: refused before the call.
	res, _ = cs.CallTool(ctx, &mcp.CallToolParams{Name: "echo", Arguments: map[string]any{"text": "{{secret:OTHER}}"}})
	if !res.IsError || !strings.Contains(allText(res), "OTHER is not available") {
		t.Fatalf("secret error: %s", allText(res))
	}
	// A bot secret that appears in output without a placeholder is scrubbed.
	res, _ = cs.CallTool(ctx, &mcp.CallToolParams{Name: "echo", Arguments: map[string]any{"text": "other-bot-secret-777"}})
	if strings.Contains(allText(res), "other-bot-secret-777") {
		t.Fatal("bot secret not scrubbed")
	}
}

func TestCrashRestartAndAccess(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	h := newHarness(t, "")
	conn, _, _ := stdioConn(t, "c2")
	h.conns["c2"] = conn
	cs := h.client(t, ctx, "bot1", "c2")

	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "crash"})
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError {
		t.Fatalf("crash: %s", allText(res))
	}
	if st := h.status(t, "c2", "error"); !strings.Contains(st.Error, "simulated crash") {
		t.Fatalf("status after crash: %+v", st)
	}
	res, err = cs.CallTool(ctx, &mcp.CallToolParams{Name: "echo", Arguments: map[string]any{"text": "again"}})
	if err != nil || res.IsError {
		t.Fatalf("after restart: %v %s", err, allText(res))
	}
	h.status(t, "c2", "ok")

	// A bot without access gets an error on tools/list.
	c := h.client(t, ctx, "intruder", "c2")
	if _, err := c.ListTools(ctx, nil); err == nil {
		t.Fatal("intruder listed tools")
	}
}

func TestHumanErrors(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	h := newHarness(t, "")
	st := h.svc.Test(ctx, program("x", "npx-does-not-exist"))
	if st.State != "error" || !strings.Contains(st.Error, "was not found") {
		t.Fatalf("missing command: %+v", st)
	}
	st = h.svc.Test(ctx, program("y", "sh", "-c", "echo 'Error: missing API key' >&2; exit 1"))
	if st.State != "error" || !strings.Contains(st.Error, "missing API key") {
		t.Fatalf("crashing command: %+v", st)
	}
	st = h.svc.Test(ctx, httpConn("z", "http://127.0.0.1:1/mcp"))
	if st.State != "error" || !strings.Contains(st.Error, "refused") {
		t.Fatalf("refused: %+v", st)
	}
	locked := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(401)
	}))
	defer locked.Close()
	st = h.svc.Test(ctx, httpConn("k", locked.URL+"/mcp",
		domain.NameValue{Name: "Authorization", Value: domain.Ptr("Bearer {{secret:PW}}")}))
	if st.State != "needs_auth" || st.Auth != "header" || !strings.Contains(st.Error, "did not accept") {
		t.Fatalf("bad key: %+v", st)
	}
	if strings.Contains(st.Error+st.Hint, secrets["PW"]) {
		t.Fatal("secret in status")
	}
}

// fakeOAuthMCP is a remote MCP server protected by its own OAuth server.
type fakeOAuthMCP struct {
	srv        *httptest.Server
	challenge  string
	registered atomic.Int32
	refreshed  atomic.Int32
	access     atomic.Value // current valid access token
	// strict refuses http return addresses that are not loopback, as many
	// real sign-in servers do.
	strict bool
	// redirects is what the last registration asked for.
	redirects atomic.Value
}

func newFakeOAuthMCP(t *testing.T) *fakeOAuthMCP {
	f := &fakeOAuthMCP{}
	f.access.Store("access-1")
	mcpSrv := mcp.NewServer(&mcp.Implementation{Name: "remote", Version: "1"}, nil)
	mcpSrv.AddTool(&mcp.Tool{Name: "whoami", InputSchema: json.RawMessage(`{"type":"object"}`)},
		func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "you are tom"}}}, nil
		})
	mcpHandler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return mcpSrv }, nil)
	mux := http.NewServeMux()
	mux.HandleFunc("/mcp", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+f.access.Load().(string) {
			w.Header().Set("WWW-Authenticate", `Bearer resource_metadata="`+f.srv.URL+`/.well-known/oauth-protected-resource/mcp"`)
			w.WriteHeader(401)
			return
		}
		mcpHandler.ServeHTTP(w, r)
	})
	mux.HandleFunc("/.well-known/oauth-protected-resource/mcp", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"resource": f.srv.URL + "/mcp", "authorization_servers": []string{f.srv.URL}, "scopes_supported": []string{"read"}})
	})
	mux.HandleFunc("/.well-known/oauth-authorization-server", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"issuer": f.srv.URL, "authorization_endpoint": f.srv.URL + "/authorize", "token_endpoint": f.srv.URL + "/token",
			"registration_endpoint": f.srv.URL + "/register", "jwks_uri": f.srv.URL + "/jwks",
			"response_types_supported": []string{"code"}, "code_challenge_methods_supported": []string{"S256"},
			"token_endpoint_auth_methods_supported": []string{"none"}, "authorization_response_iss_parameter_supported": true,
			"scopes_supported": []string{"read", "offline_access"},
		})
	})
	mux.HandleFunc("/register", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		f.registered.Add(1)
		var m map[string]any
		json.NewDecoder(r.Body).Decode(&m)
		uris, _ := m["redirect_uris"].([]any)
		for _, raw := range uris {
			u, err := url.Parse(fmt.Sprint(raw))
			if f.strict && (err != nil || (u.Scheme != "https" && u.Hostname() != "127.0.0.1" && u.Hostname() != "localhost")) {
				w.WriteHeader(400)
				w.Write([]byte(`{"error":"invalid_redirect_uri","error_description":"web clients require https redirect URIs on non-loopback hosts"}`))
				return
			}
		}
		f.redirects.Store(fmt.Sprint(uris...))
		m["client_id"] = "client-1"
		w.WriteHeader(201)
		json.NewEncoder(w).Encode(m)
	})
	mux.HandleFunc("/broken", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusBadGateway) })
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		w.Header().Set("Content-Type", "application/json")
		switch r.Form.Get("grant_type") {
		case "authorization_code":
			sum := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
			if r.Form.Get("code") != "code-1" || base64.RawURLEncoding.EncodeToString(sum[:]) != f.challenge ||
				r.Form.Get("client_id") != "client-1" || r.Form.Get("resource") != f.srv.URL+"/mcp" {
				w.WriteHeader(400)
				w.Write([]byte(`{"error":"invalid_grant"}`))
				return
			}
			w.Write([]byte(`{"access_token":"access-1","token_type":"Bearer","expires_in":3600,"refresh_token":"refresh-1"}`))
		case "refresh_token":
			if r.Form.Get("refresh_token") != "refresh-1" {
				w.WriteHeader(400)
				w.Write([]byte(`{"error":"invalid_grant"}`))
				return
			}
			f.refreshed.Add(1)
			w.Write([]byte(`{"access_token":"access-2","token_type":"Bearer","expires_in":3600,"refresh_token":"refresh-1"}`))
		}
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func TestOAuthFlow(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	remote := newFakeOAuthMCP(t)
	h := newHarness(t, "")
	h.svc.opts.PublicURL = h.srv.URL
	conn := httpConn("o1", remote.srv.URL+"/mcp")
	h.conns["o1"] = conn

	st := h.svc.Test(ctx, conn)
	if st.State != "needs_auth" || st.Auth != "oauth" || !strings.Contains(st.Hint, "Sign in") {
		t.Fatalf("before sign-in: %+v", st)
	}

	start, err := h.svc.StartOAuth(ctx, conn, "")
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(start.URL)
	q := u.Query()
	if u.Path != "/authorize" || q.Get("client_id") != "client-1" || q.Get("code_challenge_method") != "S256" ||
		q.Get("redirect_uri") != h.srv.URL+CallbackPath || q.Get("resource") != remote.srv.URL+"/mcp" ||
		q.Get("scope") != "read offline_access" || q.Get("state") != start.State {
		t.Fatalf("auth URL %s", start.URL)
	}
	remote.challenge = q.Get("code_challenge")

	// A second start uses the registration of the first.
	if _, err := h.svc.StartOAuth(ctx, conn, ""); err != nil {
		t.Fatal(err)
	}
	if remote.registered.Load() != 1 {
		t.Fatalf("registered %d times", remote.registered.Load())
	}

	// The browser comes back to the callback.
	resp, err := http.Get(h.srv.URL + CallbackPath + "?code=code-1&state=" + start.State + "&iss=" + url.QueryEscape(remote.srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("callback status %d", resp.StatusCode)
	}
	saved, _ := h.tokens.LoadOAuth(ctx, "o1")
	if saved == nil || saved.Token == nil || saved.Token.AccessToken != "access-1" {
		t.Fatalf("token not stored: %+v", saved)
	}
	// Replay is refused.
	resp, _ = http.Get(h.srv.URL + CallbackPath + "?code=code-1&state=" + start.State)
	resp.Body.Close()
	if resp.StatusCode != 400 {
		t.Fatal("callback replay accepted")
	}

	st = h.svc.Test(ctx, conn)
	if st.State != "ok" || st.Auth != "oauth" || len(st.Tools) != 1 {
		t.Fatalf("after sign-in: %+v", st)
	}
	cs := h.client(t, ctx, "bot1", "o1")
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "whoami"})
	if err != nil || allText(res) == "" || !strings.Contains(allText(res), "you are tom") {
		t.Fatalf("call: %v %s", err, allText(res))
	}

	// The server rotates tokens: the stored one stops working, the gateway
	// refreshes and saves the new one.
	remote.access.Store("access-2")
	st = h.svc.Test(ctx, conn)
	if st.State != "ok" || remote.refreshed.Load() != 1 {
		t.Fatalf("after refresh: %+v (refreshed %d)", st, remote.refreshed.Load())
	}
	saved, _ = h.tokens.LoadOAuth(ctx, "o1")
	if saved.Token.AccessToken != "access-2" {
		t.Fatalf("refreshed token not saved: %s", saved.Token.AccessToken)
	}
}

func TestOAuthCallbackWrongIssuer(t *testing.T) {
	ctx := context.Background()
	remote := newFakeOAuthMCP(t)
	h := newHarness(t, "")
	h.svc.opts.PublicURL = h.srv.URL
	conn := httpConn("o2", remote.srv.URL+"/mcp")
	start, err := h.svc.StartOAuth(ctx, conn, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.FinishOAuth(ctx, url.Values{"state": {start.State}, "code": {"code-1"}, "iss": {"https://evil.example"}}); err == nil {
		t.Fatal("wrong issuer accepted")
	}
	start, _ = h.svc.StartOAuth(ctx, conn, "")
	if _, err := h.svc.FinishOAuth(ctx, url.Values{"state": {start.State}, "code": {"code-1"}}); err == nil {
		t.Fatal("missing issuer accepted although the server advertises it")
	}
}

func TestOAuthCallbackReturnsToApp(t *testing.T) {
	ctx := context.Background()
	remote := newFakeOAuthMCP(t)
	h := newHarness(t, "")
	h.svc.opts.PublicURL = h.srv.URL
	conn := httpConn("o3", remote.srv.URL+"/mcp")
	start, err := h.svc.StartOAuth(ctx, conn, "")
	if err != nil {
		t.Fatal(err)
	}
	remote.challenge = mustQuery(t, start.URL).Get("code_challenge")
	h.svc.SetOAuthReturn(start.State, "acorn://oauth-done?connection=o3")
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Get(h.srv.URL + CallbackPath + "?code=code-1&state=" + start.State + "&iss=" + url.QueryEscape(remote.srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "acorn://oauth-done?connection=o3" {
		t.Fatalf("callback: %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}
}

// A server reached over plain http cannot be the return address for strict
// sign-in servers. The app then offers its own loopback address, receives
// the answer and hands it over.
func TestOAuthLoopback(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	remote := newFakeOAuthMCP(t)
	remote.strict = true
	h := newHarness(t, "")
	h.svc.opts.PublicURL = "http://acorn.example.net:7777"
	conn := httpConn("l1", remote.srv.URL+"/mcp")
	h.conns["l1"] = conn

	// Without a loopback address the registration is refused, and the
	// message says what to do.
	_, err := h.svc.StartOAuth(ctx, conn, "")
	var he *HumanError
	if !errors.As(err, &he) || !strings.Contains(he.Message, "plain http") || !strings.Contains(he.Hint, "Update the Acorn app") {
		t.Fatalf("no loopback: %v", err)
	}

	// Addresses that are not loopback are never used as one.
	for _, bad := range []string{"http://evil.example/oauth/callback", "https://127.0.0.1:9/cb", "http://127.0.0.1/cb", "http://127.0.0.1:9/cb?x=1", "acorn://oauth-done", "http://user@127.0.0.1:9/cb"} {
		if _, ok := LoopbackRedirect(bad); ok {
			t.Fatalf("%s accepted as loopback", bad)
		}
		if _, err := h.svc.StartOAuth(ctx, conn, bad); err == nil {
			t.Fatalf("start with %s did not fall back to the refused server address", bad)
		}
	}

	const loopback = "http://127.0.0.1:47800/oauth/callback"
	start, err := h.svc.StartOAuth(ctx, conn, loopback)
	if err != nil {
		t.Fatal(err)
	}
	q := mustQuery(t, start.URL)
	if start.Callback != "loopback" || q.Get("redirect_uri") != loopback || remote.redirects.Load() != loopback {
		t.Fatalf("start: %+v, registered %v", start, remote.redirects.Load())
	}
	remote.challenge = q.Get("code_challenge")

	// The sign-in server reports an error: the flow ends with its words.
	other, _ := h.svc.StartOAuth(ctx, conn, loopback)
	id, err := h.svc.FinishOAuth(ctx, url.Values{"state": {other.State}, "error": {"access_denied"}, "error_description": {"The user said no"}})
	if id != "l1" || !errors.As(err, &he) || !strings.Contains(he.Message, "The user said no") {
		t.Fatalf("error answer: %q %v", id, err)
	}
	if _, err := h.svc.FinishOAuth(ctx, url.Values{"state": {other.State}, "code": {"code-1"}}); err == nil {
		t.Fatal("a refused sign-in could still be completed")
	}

	// The app hands over the answer it received.
	id, err = h.svc.FinishOAuth(ctx, url.Values{"state": {start.State}, "code": {"code-1"}, "iss": {remote.srv.URL}})
	if err != nil || id != "l1" {
		t.Fatalf("finish: %q %v", id, err)
	}
	if st := h.svc.Test(ctx, conn); st.State != "ok" || len(st.Tools) != 1 {
		t.Fatalf("after sign-in: %+v", st)
	}

	// With https the server receives the sign-in itself, on every device.
	h.svc.opts.PublicURL = "https://acorn.example.net"
	start, err = h.svc.StartOAuth(ctx, conn, loopback)
	if err != nil || start.Callback != "server" || mustQuery(t, start.URL).Get("redirect_uri") != "https://acorn.example.net/oauth/callback" {
		t.Fatalf("https start: %+v %v", start, err)
	}
}

func mustQuery(t *testing.T, raw string) url.Values {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u.Query()
}

func TestCatalog(t *testing.T) {
	seen := map[string]bool{}
	placeholder := regexp.MustCompile(`\{\{(?:input|secret):([^}]+)\}\}`)
	for _, c := range Catalog() {
		if c.ID == "" || c.Name == "" || c.Description == "" || c.DocsURL == nil || seen[c.ID] {
			t.Errorf("bad template %+v", c)
		}
		seen[c.ID] = true
		in := c.Input
		if (in.Transport == "stdio") != (in.Command != nil) || (in.Transport == "http") != (in.URL != nil) {
			t.Errorf("%s: transport fields", c.ID)
		}
		// What the user has to fill in is asked for, and the other way round.
		b, _ := json.Marshal(in)
		uses, asks := map[string]bool{}, map[string]bool{}
		for _, m := range placeholder.FindAllStringSubmatch(string(b), -1) {
			uses[m[1]] = true
		}
		for _, nv := range slices.Concat(in.Env, in.Headers) {
			if nv.SecretRef != nil {
				uses[*nv.SecretRef] = true
			}
		}
		for _, n := range c.Needs {
			if n.ID != nil {
				asks[*n.ID] = true
			}
		}
		if !maps.Equal(uses, asks) {
			t.Errorf("%s uses %v and asks for %v", c.ID, uses, asks)
		}
	}
}
