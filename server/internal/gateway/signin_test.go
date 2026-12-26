package gateway

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"acorn/internal/domain"
	"acorn/internal/mcpx"
)

// signedInHarness is a gateway with one connection that is signed in, and
// a function that signs in again.
func signedInHarness(t *testing.T, ctx context.Context) (*harness, *fakeOAuthMCP, domain.Connection, func()) {
	t.Helper()
	remote := newFakeOAuthMCP(t)
	h := newHarness(t, "")
	h.svc.opts.PublicURL = h.srv.URL
	conn := httpConn("o1", remote.srv.URL+"/mcp")
	h.conns["o1"] = conn
	signIn := func() {
		start, err := h.svc.StartOAuth(ctx, conn, "")
		if err != nil {
			t.Error(err)
			return
		}
		u, _ := url.Parse(start.URL)
		remote.challenge = u.Query().Get("code_challenge")
		remote.access.Store("access-1")
		if _, err := h.svc.FinishOAuth(ctx, url.Values{"code": {"code-1"}, "state": {start.State}, "iss": {remote.srv.URL}}); err != nil {
			t.Error(err)
		}
	}
	signIn()
	return h, remote, conn, signIn
}

// expire makes the server refuse the token and its refresh token.
func expire(t *testing.T, ctx context.Context, h *harness, remote *fakeOAuthMCP) {
	t.Helper()
	remote.access.Store("nobody-has-this")
	st, _ := h.tokens.LoadOAuth(ctx, "o1")
	st.Token.RefreshToken = "revoked"
	if err := h.tokens.SaveOAuth(ctx, "o1", st); err != nil {
		t.Fatal(err)
	}
}

func TestExpiredSignInAsksAndGoesOn(t *testing.T) {
	for _, live := range []bool{true, false} { // the token dies during a session, or before it opens
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		h, remote, _, signIn := signedInHarness(t, ctx)
		var asked atomic.Int32
		h.svc.hooks.SignIn = func(ctx context.Context, in SignInRequest) (bool, string) {
			asked.Add(1)
			if in.BotID != "bot1" || in.ConnectionName != "Remote" || in.NoWait {
				t.Errorf("request %+v", in)
			}
			signIn()
			return true, ""
		}
		var list atomic.Value
		h.svc.hooks.SaveTools = func(id string, b []byte) { list.Store(b) }
		h.svc.hooks.LoadTools = func(ctx context.Context, id string) []byte { b, _ := list.Load().([]byte); return b }
		cs := h.client(t, ctx, "bot1", "o1")
		if res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "whoami"}); err != nil || !strings.Contains(allText(res), "you are tom") {
			t.Fatalf("first call: %v %s", err, allText(res))
		}
		expire(t, ctx, h, remote)
		if !live {
			h.svc.Invalidate("o1")
			// A session that opens now still sees the tools.
			tools, err := cs.ListTools(ctx, nil)
			if err != nil || len(tools.Tools) != 1 || tools.Tools[0].Name != "whoami" {
				t.Fatalf("tools while expired: %v %+v", err, tools)
			}
		}
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "whoami"})
		if err != nil || res.IsError || !strings.Contains(allText(res), "you are tom") {
			t.Fatalf("live=%v: call after sign-in: %v %s", live, err, allText(res))
		}
		if asked.Load() != 1 {
			t.Fatalf("live=%v: asked %d times", live, asked.Load())
		}
		cancel()
	}
}

func TestExpiredSignInDeclined(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	h, remote, conn, _ := signedInHarness(t, ctx)
	h.svc.Test(ctx, conn)
	expire(t, ctx, h, remote)
	h.svc.Invalidate("o1")
	var noWait bool
	h.svc.hooks.SignIn = func(ctx context.Context, in SignInRequest) (bool, string) {
		noWait = in.NoWait
		return false, "Go on without it."
	}
	res, err := h.svc.CallTool(WithoutWaiting(ctx), "o1", mcpx.ToolCall{Name: "whoami", Session: domain.ChatSession("bot1")})
	if err != nil || !res.IsError || !strings.Contains(allText(res), "Go on without it.") || !noWait {
		t.Fatalf("%v %s nowait=%v", err, allText(res), noWait)
	}
}

// The user can give a connection the address of another server. The token of
// the first one must not go there.
func TestTokenStaysWithItsServer(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	h, _, conn, _ := signedInHarness(t, ctx)
	var got atomic.Value
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if a := r.Header.Get("Authorization"); a != "" {
			got.Store(a)
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer other.Close()
	conn.URL = domain.Ptr(other.URL + "/mcp")
	if st := h.svc.Test(ctx, conn); st.State != "needs_auth" || st.Auth != "oauth" {
		t.Errorf("%+v", st)
	}
	if a := got.Load(); a != nil {
		t.Errorf("the other server got %v", a)
	}
}

// Who opens the sign-in page and closes it again keeps the sign-in that works.
func TestAbandonedSignInChangesNothing(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	h, remote, conn, _ := signedInHarness(t, ctx)
	before, _ := h.tokens.LoadOAuth(ctx, "o1")
	if _, err := h.svc.StartOAuth(ctx, conn, "http://127.0.0.1:47800/oauth/callback"); err != nil {
		t.Fatal(err)
	}
	if after, _ := h.tokens.LoadOAuth(ctx, "o1"); !reflect.DeepEqual(before, after) {
		t.Errorf("stored %+v, was %+v", after, before)
	}
	remote.access.Store("access-2") // only a renewal helps, with the old registration
	if st := h.svc.Test(ctx, conn); st.State != "ok" {
		t.Errorf("%+v", st)
	}
}

// Some servers let everybody connect and ask for the sign-in at the tool list.
func TestSignInIsAskedForAtTheToolList(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	up := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server {
		return mcp.NewServer(&mcp.Implementation{Name: "open door", Version: "1"}, &mcp.ServerOptions{Capabilities: &mcp.ServerCapabilities{Tools: &mcp.ToolCapabilities{}}})
	}, nil)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if strings.Contains(string(body), "tools/list") {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		up.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	h := newHarness(t, "")
	if st := h.svc.Test(ctx, httpConn("c1", srv.URL)); st.State != "needs_auth" || st.Auth != "oauth" || !strings.Contains(st.Error, "sign in") {
		t.Errorf("%+v", st)
	}
}

func TestSignInServerIsDown(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	h, remote, conn, _ := signedInHarness(t, ctx)
	remote.access.Store("access-2")
	st, _ := h.tokens.LoadOAuth(ctx, "o1")
	for name, address := range map[string]string{"down": "http://127.0.0.1:1/token", "broken": remote.srv.URL + "/broken"} {
		st.TokenURL = address
		h.tokens.SaveOAuth(ctx, "o1", st)
		if got := h.svc.Test(ctx, conn); got.State != "error" || !strings.Contains(got.Error, "sign-in server could not be reached") {
			t.Errorf("%s: %+v", name, got)
		}
	}
}
