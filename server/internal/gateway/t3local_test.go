package gateway

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// fakeT3 is T3 Code's sign-in and MCP server as seen from Acorn.
type fakeT3 struct {
	srv  *httptest.Server
	home string

	mu         sync.Mutex
	valid      map[string]bool // keys T3 accepts
	codes      map[string]string
	challenges map[string]string // auth code → PKCE challenge
	pairings   atomic.Int32
	registers  atomic.Int32
	revoked    []string
	lastAccess string
	n          int
}

func newFakeT3(t *testing.T) *fakeT3 {
	f := &fakeT3{home: t.TempDir(), valid: map[string]bool{}, codes: map[string]string{}, challenges: map[string]string{}}
	mcpSrv := mcp.NewServer(&mcp.Implementation{Name: "T3 Code", Version: "0.1.16"}, nil)
	mcpSrv.AddTool(&mcp.Tool{Name: "t3_thread_list", InputSchema: json.RawMessage(`{"type":"object"}`)},
		func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "no threads"}}}, nil
		})
	mcpHandler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return mcpSrv }, nil)
	mux := http.NewServeMux()
	mux.HandleFunc("/mcp", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		ok := f.valid[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")]
		f.mu.Unlock()
		if !ok {
			w.Header().Set("WWW-Authenticate", `Bearer resource_metadata="`+f.srv.URL+`/.well-known/oauth-protected-resource/mcp"`)
			w.WriteHeader(401)
			return
		}
		mcpHandler.ServeHTTP(w, r)
	})
	mux.HandleFunc("/.well-known/oauth-protected-resource/mcp", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"resource": f.srv.URL + "/mcp", "authorization_servers": []string{f.srv.URL},
			"scopes_supported": []string{"orchestration:read", "orchestration:operate"}})
	})
	mux.HandleFunc("/.well-known/oauth-authorization-server", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"issuer": f.srv.URL, "authorization_endpoint": f.srv.URL + "/oauth/mcp/authorize", "token_endpoint": f.srv.URL + "/oauth/mcp/token",
			"registration_endpoint": f.srv.URL + "/oauth/mcp/register", "revocation_endpoint": f.srv.URL + "/oauth/mcp/revoke",
			"response_types_supported": []string{"code"}, "grant_types_supported": []string{"authorization_code"},
			"code_challenge_methods_supported": []string{"S256"}, "token_endpoint_auth_methods_supported": []string{"none"},
			"authorization_response_iss_parameter_supported": true,
		})
	})
	mux.HandleFunc("/oauth/mcp/register", func(w http.ResponseWriter, r *http.Request) {
		var m map[string]any
		json.NewDecoder(r.Body).Decode(&m)
		if fmt.Sprint(m["grant_types"]) != "[authorization_code]" || fmt.Sprint(m["redirect_uris"]) != "["+t3Redirect+"]" {
			w.WriteHeader(400)
			fmt.Fprintf(w, `{"error":"invalid_client_metadata","error_description":"bad %v"}`, m)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		f.registers.Add(1)
		m["client_id"] = "signed-client"
		w.WriteHeader(201)
		json.NewEncoder(w).Encode(m)
	})
	mux.HandleFunc("/oauth/mcp/decision", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Authorization map[string]string `json:"authorization"`
			Decision      map[string]string `json:"decision"`
		}
		json.NewDecoder(r.Body).Decode(&body)
		a, d := body.Authorization, body.Decision
		f.mu.Lock()
		defer f.mu.Unlock()
		if d["_tag"] != "pairing-code" || f.codes[d["code"]] == "" || a["client_id"] != "signed-client" ||
			a["resource"] != f.srv.URL+"/mcp" || a["code_challenge_method"] != "S256" || a["redirect_uri"] != t3Redirect {
			w.WriteHeader(400)
			w.Write([]byte(`{"message":"The code could not be checked. Try again."}`))
			return
		}
		if d["access"] == "full-access" && !strings.Contains(f.codes[d["code"]], "--scope settings:write --scope source-control:write") {
			w.WriteHeader(400)
			w.Write([]byte(`{"message":"That pairing code cannot grant this access."}`))
			return
		}
		delete(f.codes, d["code"]) // one use
		f.lastAccess = d["access"]
		f.n++
		code := fmt.Sprintf("auth-%d", f.n)
		f.challenges[code] = a["code_challenge"]
		q := url.Values{"code": {code}, "state": {a["state"]}, "iss": {f.srv.URL}}
		json.NewEncoder(w).Encode(map[string]string{"redirectTo": a["redirect_uri"] + "?" + q.Encode()})
	})
	mux.HandleFunc("/oauth/mcp/token", func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		f.mu.Lock()
		defer f.mu.Unlock()
		ch := f.challenges[r.Form.Get("code")]
		delete(f.challenges, r.Form.Get("code"))
		sum := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
		if ch == "" || base64.RawURLEncoding.EncodeToString(sum[:]) != ch || r.Form.Get("resource") != f.srv.URL+"/mcp" {
			w.WriteHeader(400)
			w.Write([]byte(`{"error":"invalid_grant"}`))
			return
		}
		key := "key-" + r.Form.Get("code")
		f.valid[key] = true
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"access_token":%q,"token_type":"Bearer","expires_in":2592000,"scope":"orchestration:read orchestration:operate"}`, key)
	})
	mux.HandleFunc("/oauth/mcp/revoke", func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		f.mu.Lock()
		defer f.mu.Unlock()
		delete(f.valid, r.Form.Get("token"))
		f.revoked = append(f.revoked, r.Form.Get("token"))
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)

	u, _ := url.Parse(f.srv.URL)
	os.MkdirAll(filepath.Join(f.home, "userdata"), 0o755)
	rt, _ := json.Marshal(map[string]any{"version": 1, "port": json.Number(u.Port()), "origin": f.srv.URL, "serverVersion": "0.1.16"})
	os.WriteFile(filepath.Join(f.home, "userdata", "server-runtime.json"), rt, 0o644)
	return f
}

// pairingCode is what the fake t3 program prints.
func (f *fakeT3) pairingCode(args string) string {
	f.pairings.Add(1)
	f.mu.Lock()
	defer f.mu.Unlock()
	code := fmt.Sprintf("PAIR%d", f.pairings.Load())
	f.codes[code] = args
	return code
}

// fakeT3Command writes a t3 program that asks the test for a pairing code.
func fakeT3Command(t *testing.T, f *fakeT3) string {
	mux := http.NewServeMux()
	var args atomic.Value
	mux.HandleFunc("/code", func(w http.ResponseWriter, r *http.Request) {
		args.Store(r.URL.Query().Get("args"))
		fmt.Fprintf(w, `{"id":"p1","credential":%q,"label":"Acorn sign-in","scopes":["orchestration:read","orchestration:operate"]}`, f.pairingCode(r.URL.Query().Get("args")))
	})
	cs := httptest.NewServer(mux)
	t.Cleanup(cs.Close)
	script := filepath.Join(t.TempDir(), "t3")
	os.WriteFile(script, []byte("#!/bin/sh\nexec curl -sf --get --data-urlencode \"args=$*\" "+cs.URL+"/code\n"), 0o755)
	t.Cleanup(func() {
		if a, _ := args.Load().(string); a != "" && !strings.HasPrefix(a, "auth pairing create --base-dir "+f.home+" --scope orchestration:read --scope orchestration:operate ") {
			t.Errorf("t3 called with %q", a)
		}
	})
	return script
}

func TestLocalT3SignIn(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	f := newFakeT3(t)
	h := newHarness(t, "")
	h.svc.opts.T3Home = f.home
	h.svc.opts.T3Command = fakeT3Command(t, f)
	h.svc.opts.T3Access = "full-access"
	oldMin := t3MinResign
	t3MinResign = 0
	defer func() { t3MinResign = oldMin }()

	// The catalog offers T3 Code first, with the address from its runtime file.
	tpls := h.svc.Templates()
	if len(tpls) == 0 || tpls[0].ID != "t3code" || tpls[0].URL != f.srv.URL+"/mcp" || tpls[0].Auth != "none" {
		t.Fatalf("catalog: %+v", tpls[0])
	}
	conn := Connection{ID: "t3", Name: "T3 Code", Transport: "http", URL: tpls[0].URL}
	h.conns["t3"] = conn
	if !h.svc.IsLocalT3(conn) {
		t.Fatal("not recognised as local T3 Code")
	}
	other := conn
	other.Headers = []NameValue{{Name: "Authorization", Value: "Bearer mine"}}
	if h.svc.IsLocalT3(other) {
		t.Fatal("a connection with its own key must be left alone")
	}

	// One click: the first test signs in by itself.
	st := h.svc.Test(ctx, conn)
	if st.State != "ok" || st.Auth != "header" || len(st.Tools) != 1 {
		t.Fatalf("first test: %+v", st)
	}
	saved, _ := h.tokens.LoadOAuth(ctx, "t3")
	if saved == nil || saved.Local != t3LocalMarker || saved.Token.AccessToken != "key-auth-1" || time.Until(saved.Token.Expiry) < 29*24*time.Hour {
		t.Fatalf("stored: %+v", saved)
	}
	if f.lastAccess != "full-access" || f.pairings.Load() != 1 || f.registers.Load() != 1 {
		t.Fatalf("access %q pairings %d registers %d", f.lastAccess, f.pairings.Load(), f.registers.Load())
	}
	cs := h.client(t, ctx, "bot1", "t3")
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "t3_thread_list"})
	if err != nil || !strings.Contains(allText(res), "no threads") {
		t.Fatalf("call: %v %s", err, allText(res))
	}

	// A usable key is kept.
	if st := h.svc.Test(ctx, conn); st.State != "ok" || f.pairings.Load() != 1 {
		t.Fatalf("second test: %+v pairings %d", st, f.pairings.Load())
	}

	// The key is removed in T3 Code: the next try signs in again, without
	// asking the user, and reuses the registration.
	f.mu.Lock()
	delete(f.valid, "key-auth-1")
	f.mu.Unlock()
	st = h.svc.Test(ctx, conn)
	if st.State != "ok" {
		if st.State == "needs_auth" || !strings.Contains(st.Hint, "Test") {
			t.Fatalf("refused key must not ask for a browser sign-in: %+v", st)
		}
		st = h.svc.Test(ctx, conn)
	}
	saved, _ = h.tokens.LoadOAuth(ctx, "t3")
	if st.State != "ok" || saved.Token.AccessToken != "key-auth-2" || f.registers.Load() != 1 {
		t.Fatalf("after removal: %+v key %s registers %d", st, saved.Token.AccessToken, f.registers.Load())
	}

	// A day before the key ends, a new one replaces it and the old one is revoked.
	saved.Token.Expiry = time.Now().Add(time.Hour)
	h.tokens.SaveOAuth(ctx, "t3", saved)
	if st := h.svc.Test(ctx, conn); st.State != "ok" {
		t.Fatalf("renewal: %+v", st)
	}
	saved, _ = h.tokens.LoadOAuth(ctx, "t3")
	f.mu.Lock()
	revoked := fmt.Sprint(f.revoked)
	f.mu.Unlock()
	if saved.Token.AccessToken != "key-auth-3" || !strings.Contains(revoked, "key-auth-2") {
		t.Fatalf("renewal: key %s revoked %s", saved.Token.AccessToken, revoked)
	}

	// A key made with another access level is replaced, also one from before
	// the level was stored (it had the default level).
	saved.Access = ""
	h.tokens.SaveOAuth(ctx, "t3", saved)
	if st := h.svc.Test(ctx, conn); st.State != "ok" {
		t.Fatalf("changed access: %+v", st)
	}
	saved, _ = h.tokens.LoadOAuth(ctx, "t3")
	f.mu.Lock()
	revoked = fmt.Sprint(f.revoked)
	f.mu.Unlock()
	if saved.Token.AccessToken != "key-auth-4" || saved.Access != "full-access" || !strings.Contains(revoked, "key-auth-3") {
		t.Fatalf("changed access: key %s access %q revoked %s", saved.Token.AccessToken, saved.Access, revoked)
	}

	// The app's Sign in button does not open a browser for T3 Code.
	if _, err := h.svc.StartOAuthVia(ctx, conn, "http://127.0.0.1:5555/cb"); err == nil || !strings.Contains(err.Error(), "by itself") {
		t.Fatalf("start oauth: %v", err)
	}

	// Deleting the connection revokes its key in T3 Code.
	h.svc.ReleaseLocalT3(ctx, conn)
	f.mu.Lock()
	revoked = fmt.Sprint(f.revoked)
	stillValid := f.valid["key-auth-4"]
	f.mu.Unlock()
	if gone, _ := h.tokens.LoadOAuth(ctx, "t3"); gone != nil || stillValid || !strings.Contains(revoked, "key-auth-4") {
		t.Fatalf("release: stored %+v valid %v revoked %s", gone, stillValid, revoked)
	}
}

func TestLocalT3NotInstalled(t *testing.T) {
	h := newHarness(t, "")
	h.svc.opts.T3Home = t.TempDir() // no runtime file
	for _, tpl := range h.svc.Templates() {
		if tpl.ID == "t3code" {
			t.Fatal("T3 Code offered without T3 Code")
		}
	}
	if h.svc.IsLocalT3(Connection{ID: "x", Transport: "http", URL: "http://127.0.0.1:3773/mcp"}) {
		t.Fatal("recognised without T3 Code")
	}
}

func TestT3Scopes(t *testing.T) {
	for _, a := range T3Accesses {
		want := 2
		if a == "full-access" {
			want = 4
		}
		if got := t3Scopes(a); len(got) != want {
			t.Errorf("%s: %v", a, got)
		}
	}
}
