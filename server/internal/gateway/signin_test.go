package gateway

import (
	"context"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// signedInHarness is a gateway with one connection that is signed in, and
// a function that signs in again.
func signedInHarness(t *testing.T, ctx context.Context) (*harness, *fakeOAuthMCP, Connection, func()) {
	t.Helper()
	remote := newFakeOAuthMCP(t)
	h := newHarness(t, "")
	h.svc.opts.PublicURL = h.srv.URL
	conn := Connection{ID: "o1", Name: "Remote", Transport: "http", URL: remote.srv.URL + "/mcp"}
	h.conns["o1"] = conn
	signIn := func() {
		start, err := h.svc.StartOAuth(ctx, conn)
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
	res, err := h.svc.Call(WithoutWaiting(ctx), "bot1", conn, "whoami", nil, "")
	if err != nil || !res.IsError || !strings.Contains(allText(res), "Go on without it.") || !noWait {
		t.Fatalf("%v %s nowait=%v", err, allText(res), noWait)
	}
}
