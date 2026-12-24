package mcpx

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"acorn/internal/tools"
)

type testProvider struct{ calls atomic.Int32 }

var png1x1 = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="

func (p *testProvider) ToolsFor(ctx context.Context, botID string) ([]tools.Tool, error) {
	ro := true
	ts := []tools.Tool{
		{
			Name: "echo", Description: "Echo text back.", Kind: "acorn",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"text":{"type":"string"}},"required":["text"]}`),
			Annotations: tools.Annotations{Title: "Echo", ReadOnlyHint: &ro},
			Handler: func(ctx context.Context, c tools.Call) (tools.Result, error) {
				p.calls.Add(1)
				var a struct{ Text string }
				if err := json.Unmarshal(c.Args, &a); err != nil {
					return tools.Error("bad args"), nil
				}
				return tools.Text(c.BotID + ":" + a.Text), nil
			},
		},
		{
			Name: "picture", Description: "Returns an image.",
			Handler: func(ctx context.Context, c tools.Call) (tools.Result, error) {
				return tools.Result{Content: []tools.Content{{Type: "text", Text: "here"}, {Type: "image", MimeType: "image/png", Data: png1x1}}}, nil
			},
		},
		{
			Name: "fails", Description: "Returns a Go error.",
			Handler: func(ctx context.Context, c tools.Call) (tools.Result, error) {
				return tools.Result{}, errors.New("database is locked")
			},
		},
		{
			Name: "panics", Description: "Panics.",
			Handler: func(ctx context.Context, c tools.Call) (tools.Result, error) { panic("boom") },
		},
	}
	if botID == "admin" {
		ts = append(ts, tools.Tool{Name: "bot_delete", Description: "Only for admin.", Handler: func(ctx context.Context, c tools.Call) (tools.Result, error) {
			return tools.Text("deleted"), nil
		}})
	}
	return ts, nil
}

func testAuth(ctx context.Context, botID, token string) error {
	if token == "tok-"+botID {
		return nil
	}
	return errors.New("bad token")
}

type bearer struct {
	token string
	base  http.RoundTripper
}

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return b.base.RoundTrip(r)
}

func newTestServer(t *testing.T) (*httptest.Server, *testProvider) {
	t.Helper()
	p := &testProvider{}
	mux := http.NewServeMux()
	mux.Handle("/mcp/bots/{botId}", NewHandler(p, testAuth, Options{Instructions: "Acorn tools."}))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, p
}

func connect(t *testing.T, ctx context.Context, url, token string) (*mcp.ClientSession, error) {
	t.Helper()
	c := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	return c.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint:   url,
		HTTPClient: &http.Client{Transport: bearer{token, http.DefaultTransport}},
		MaxRetries: -1,
	}, nil)
}

func TestServeOverHTTP(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	srv, p := newTestServer(t)
	cs, err := connect(t, ctx, srv.URL+"/mcp/bots/bot1", "tok-bot1")
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	if got := cs.InitializeResult().Instructions; got != "Acorn tools." {
		t.Errorf("instructions %q", got)
	}
	lt, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	names := []string{}
	for _, tl := range lt.Tools {
		names = append(names, tl.Name)
	}
	if strings.Join(names, ",") != "echo,picture,fails,panics" {
		t.Fatalf("tools %v", names)
	}
	if a := lt.Tools[0].Annotations; a == nil || !a.ReadOnlyHint || a.Title != "Echo" {
		t.Errorf("annotations %+v", a)
	}

	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "echo", Arguments: map[string]any{"text": "hi"}})
	if err != nil {
		t.Fatal(err)
	}
	if res.IsError || res.Content[0].(*mcp.TextContent).Text != "bot1:hi" {
		t.Fatalf("echo: %+v", res.Content[0])
	}
	if p.calls.Load() != 1 {
		t.Fatal("handler not called")
	}

	res, err = cs.CallTool(ctx, &mcp.CallToolParams{Name: "picture"})
	if err != nil {
		t.Fatal(err)
	}
	img, ok := res.Content[1].(*mcp.ImageContent)
	if !ok || img.MIMEType != "image/png" || base64.StdEncoding.EncodeToString(img.Data) != png1x1 {
		t.Fatalf("image: %#v", res.Content[1])
	}

	for _, name := range []string{"fails", "panics", "nope"} {
		res, err = cs.CallTool(ctx, &mcp.CallToolParams{Name: name})
		if err != nil {
			t.Fatalf("%s: protocol error %v", name, err)
		}
		if !res.IsError {
			t.Fatalf("%s: want tool error", name)
		}
		t.Logf("%s → %s", name, res.Content[0].(*mcp.TextContent).Text)
	}
}

func TestPerBotToolsAndAuth(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	srv, _ := newTestServer(t)

	// Wrong token: rejected.
	if cs, err := connect(t, ctx, srv.URL+"/mcp/bots/bot1", "tok-admin"); err == nil {
		cs.Close()
		t.Fatal("token of another bot accepted")
	}
	resp, err := http.Post(srv.URL+"/mcp/bots/bot1", "application/json", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized || !strings.HasPrefix(resp.Header.Get("WWW-Authenticate"), "Bearer") {
		t.Fatalf("no token: %d", resp.StatusCode)
	}

	cs, err := connect(t, ctx, srv.URL+"/mcp/bots/admin", "tok-admin")
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	lt, _ := cs.ListTools(ctx, nil)
	if len(lt.Tools) != 5 || lt.Tools[4].Name != "bot_delete" {
		t.Fatalf("admin tools: %d", len(lt.Tools))
	}
}

func TestBridge(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	srv, _ := newTestServer(t)

	// client → bridge stdin, bridge stdout → client
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	done := make(chan error, 1)
	go func() {
		done <- RunBridge(ctx, srv.URL+"/mcp/bots/bot7", "tok-bot7", inR, outW)
		outW.Close()
	}()
	c := mcp.NewClient(&mcp.Implementation{Name: "stdio-agent", Version: "1"}, nil)
	cs, err := c.Connect(ctx, &mcp.IOTransport{Reader: outR, Writer: inW}, nil)
	if err != nil {
		t.Fatal(err)
	}
	lt, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(lt.Tools) != 4 {
		t.Fatalf("tools via bridge: %d", len(lt.Tools))
	}
	// Parallel calls through the bridge.
	errs := make(chan error, 5)
	for i := 0; i < 5; i++ {
		go func(i int) {
			res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "echo", Arguments: map[string]any{"text": strings.Repeat("x", i)}})
			if err == nil && res.Content[0].(*mcp.TextContent).Text != "bot7:"+strings.Repeat("x", i) {
				err = errors.New("wrong echo")
			}
			errs <- err
		}(i)
	}
	for i := 0; i < 5; i++ {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	cs.Close() // closes inW → bridge sees EOF
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("bridge: %v", err)
		}
	case <-ctx.Done():
		t.Fatal("bridge did not stop on EOF")
	}
}

func TestBridgeBadToken(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	srv, _ := newTestServer(t)
	in := strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"x","version":"1"}}}` + "\n")
	var out strings.Builder
	if err := RunBridge(ctx, srv.URL+"/mcp/bots/bot1", "wrong", in, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `"id":1`) || !strings.Contains(out.String(), "rejected the bot token") {
		t.Fatalf("want JSON-RPC error, got %s", out.String())
	}
}

type slowProvider struct{}

func (slowProvider) ToolsFor(ctx context.Context, botID string) ([]tools.Tool, error) {
	return []tools.Tool{{
		Name: "slow", Description: "Waits, like a call that needs approval.",
		Handler: func(ctx context.Context, c tools.Call) (tools.Result, error) {
			select {
			case <-time.After(400 * time.Millisecond):
			case <-ctx.Done():
			}
			return tools.Text("done"), nil
		},
	}}, nil
}

// A tool call that runs for a long time tells the client that it still
// runs, so that the client does not give up on it.
func TestRunningToolCallSendsProgress(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	mux := http.NewServeMux()
	mux.Handle("/mcp/bots/{botId}", NewHandler(slowProvider{}, testAuth, Options{ProgressInterval: 50 * time.Millisecond}))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	var seen atomic.Int32
	c := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, &mcp.ClientOptions{
		ProgressNotificationHandler: func(ctx context.Context, r *mcp.ProgressNotificationClientRequest) {
			if r.Params.ProgressToken == "tok-1" {
				seen.Add(1)
			}
		},
	})
	cs, err := c.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint:   srv.URL + "/mcp/bots/bot1",
		HTTPClient: &http.Client{Transport: bearer{"tok-bot1", http.DefaultTransport}},
		MaxRetries: -1,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()

	params := &mcp.CallToolParams{Name: "slow"}
	params.SetProgressToken("tok-1")
	res, err := cs.CallTool(ctx, params)
	if err != nil {
		t.Fatal(err)
	}
	if res.Content[0].(*mcp.TextContent).Text != "done" {
		t.Fatalf("result %+v", res.Content[0])
	}
	if n := seen.Load(); n < 3 {
		t.Fatalf("progress notifications: %d, want at least 3", n)
	}
	// Without a progress token the call works and nothing is sent.
	time.Sleep(150 * time.Millisecond) // a last notification of the first call may still be on its way
	seen.Store(0)
	if _, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "slow"}); err != nil {
		t.Fatal(err)
	}
	if n := seen.Load(); n != 0 {
		t.Fatalf("progress without a token: %d", n)
	}
}
