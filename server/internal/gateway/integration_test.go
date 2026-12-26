//go:build integration

// Real runs against live services:
//
//	heavy go test -tags integration -run Integration -v ./internal/gateway/
//
// Needs network, Node.js and Chromium for Playwright
// (npx playwright install --with-deps chromium).
package gateway

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"acorn/internal/domain"
)

const demoPassword = "made-up-password-value"

// loginPage shows what was typed in after the login, as careless pages do.
func loginPage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if r.Method == http.MethodPost && r.FormValue("user") == "tom" && r.FormValue("password") == demoPassword {
		fmt.Fprintf(w, "<h1>You logged into a secure area!</h1><p>Your password is %s</p>", demoPassword)
		return
	}
	fmt.Fprint(w, `<form method="post"><label>Username <input name="user"></label>
<label>Password <input name="password" type="password"></label><button>Login</button></form>`)
}

func TestIntegrationPlaywrightLoginWithSecret(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	h := newHarness(t, "")
	secrets["DEMO_PASSWORD"] = demoPassword
	var conn domain.Connection
	for _, c := range Catalog() {
		if c.ID == "playwright" {
			conn = domain.Connection{ID: "pw", ConnectionInput: c.Input}
		}
	}
	// The connection exactly as the catalog creates it.
	h.conns["pw"] = conn
	site := httptest.NewServer(http.HandlerFunc(loginPage))
	defer site.Close()

	st := h.svc.Test(ctx, h.conns["pw"])
	if st.State != "ok" {
		t.Fatalf("playwright did not start: %+v", st)
	}
	t.Logf("playwright tools: %d", len(st.Tools))

	cs := h.client(t, ctx, "bot1", "pw")
	var transcript strings.Builder
	call := func(name string, args map[string]any) string {
		t.Helper()
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		// The transcript is the full JSON (every field the bot receives).
		transcript.WriteString(allText(res))
		var text strings.Builder
		for _, c := range res.Content {
			if tc, ok := c.(*mcp.TextContent); ok {
				text.WriteString(tc.Text + "\n")
			}
		}
		if res.IsError {
			t.Fatalf("%s failed: %s", name, text.String())
		}
		return text.String()
	}
	ref := func(snapshot, role, name string) string {
		t.Helper()
		re := regexp.MustCompile(role + ` "[^"\n]*` + regexp.QuoteMeta(name) + `[^"\n]*"[^\n]*?\[ref=(\w+)\]`)
		m := re.FindStringSubmatch(snapshot)
		if m == nil {
			t.Fatalf("no %s %q in snapshot:\n%s", role, name, snapshot)
		}
		return m[1]
	}

	snap := call("browser_navigate", map[string]any{"url": site.URL})
	if !strings.Contains(snap, "Username") {
		snap = call("browser_snapshot", map[string]any{})
	}
	userRef := ref(snap, "textbox", "Username")
	passRef := ref(snap, "textbox", "Password")
	btnRef := ref(snap, "button", "Login")

	call("browser_type", map[string]any{"element": "Username", "target": userRef, "text": "tom"})
	typed := call("browser_type", map[string]any{"element": "Password", "target": passRef, "text": "{{secret:DEMO_PASSWORD}}"})
	t.Logf("password step result (scrubbed): %.400s", typed)
	after := call("browser_click", map[string]any{"element": "Login button", "target": btnRef})
	if !strings.Contains(after, "You logged into a secure area!") {
		after = call("browser_snapshot", map[string]any{})
	}
	if !strings.Contains(after, "You logged into a secure area!") {
		t.Fatalf("login did not succeed:\n%s", after)
	}

	all := transcript.String()
	forms := []string{
		demoPassword,
		url.QueryEscape(demoPassword),
		base64.StdEncoding.EncodeToString([]byte(demoPassword)),
		strings.TrimRight(base64.StdEncoding.EncodeToString([]byte(demoPassword)), "="),
	}
	for _, f := range forms {
		if strings.Contains(all, f) {
			t.Fatalf("secret form %q reached the bot", f)
		}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, a := range h.approvals {
		if strings.Contains(string(a.Args), demoPassword) {
			t.Fatal("secret value shown in an approval request")
		}
	}
	t.Logf("replacements seen in results: %d; calls approved: %d", strings.Count(all, "[secret:DEMO_PASSWORD]"), len(h.approvals))
}

func TestIntegrationKernelOAuthDiscovery(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	h := newHarness(t, "http://127.0.0.1:7777")
	conn := httpConn("kernel", "https://mcp.onkernel.com/mcp")

	st := h.svc.Test(ctx, conn)
	if st.State != "needs_auth" || st.Auth != "oauth" {
		t.Fatalf("Kernel status before sign-in: %+v", st)
	}
	t.Logf("status: %s / %s / %s", st.State, st.Error, st.Hint)

	d, err := h.svc.Discover(ctx, conn)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("resource %s, issuer %s, registration %s", d.Resource, d.AuthServer.Issuer, d.AuthServer.RegistrationEndpoint)

	start, err := h.svc.StartOAuth(ctx, conn, "")
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(start.URL)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	t.Logf("authorization URL: %s://%s%s (client_id=%s)", u.Scheme, u.Host, u.Path, q.Get("client_id"))
	if u.Host != "auth.onkernel.com" || q.Get("client_id") == "" || q.Get("code_challenge_method") != "S256" ||
		q.Get("code_challenge") == "" || q.Get("redirect_uri") != "http://127.0.0.1:7777/oauth/callback" ||
		q.Get("resource") != "https://mcp.onkernel.com/mcp" || q.Get("response_type") != "code" {
		t.Fatalf("bad authorization URL %s", start.URL)
	}
	// The authorization server accepts the request (shows a login page or
	// redirects to one) instead of rejecting the client or parameters.
	noRedirect := &http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := noRedirect.Get(start.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	t.Logf("authorization endpoint answered %d %s", resp.StatusCode, resp.Header.Get("Location"))
	if resp.StatusCode >= 400 {
		t.Fatalf("authorization endpoint rejected the request: %d", resp.StatusCode)
	}
	if loc := resp.Header.Get("Location"); strings.Contains(loc, "error=") {
		t.Fatalf("authorization endpoint redirected with an error: %s", loc)
	}
}
