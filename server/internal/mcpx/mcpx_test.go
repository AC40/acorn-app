package mcpx

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"acorn/internal/domain"
	"acorn/internal/tools"
)

type testProvider struct{ calls atomic.Int32 }

var png1x1 = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="

func (p *testProvider) ToolsFor(ctx context.Context, botID string) ([]tools.Tool, error) {
	ts := []tools.Tool{
		{
			Name: "echo", Description: "Echo text back.", Kind: "acorn",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"text":{"type":"string"}},"required":["text"]}`),
			Title:       "Echo", Class: domain.ToolClass{Effect: domain.Reads},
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
	mux.Handle("/mcp/bots/{botId}", NewHandler(p, testAuth, Options{}))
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

func TestRunningToolCallSendsProgress(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	h := NewHandler(slowProvider{}, testAuth, Options{})
	h.progress = 50 * time.Millisecond
	mux := http.NewServeMux()
	mux.Handle("/mcp/bots/{botId}", h)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	call := func(params *mcp.CallToolParams) int32 {
		var seen atomic.Int32
		c := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, &mcp.ClientOptions{
			ProgressNotificationHandler: func(context.Context, *mcp.ProgressNotificationClientRequest) { seen.Add(1) },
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
		res, err := cs.CallTool(ctx, params)
		if err != nil {
			t.Fatal(err)
		}
		if res.Content[0].(*mcp.TextContent).Text != "done" {
			t.Fatalf("result %+v", res.Content[0])
		}
		return seen.Load()
	}
	params := &mcp.CallToolParams{Name: "slow"}
	params.SetProgressToken("tok-1")
	if n := call(params); n < 3 {
		t.Fatalf("progress notifications: %d, want at least 3", n)
	}
	if n := call(&mcp.CallToolParams{Name: "slow"}); n != 0 {
		t.Fatalf("progress without a token: %d", n)
	}
}

func TestLoadedToolsAreMarkedForEachAgent(t *testing.T) {
	marked := ToMCPTool(tools.Tool{Name: "memory", Always: true}).Meta
	if marked["anthropic/alwaysLoad"] != true || marked["antigravity/alwaysLoad"] != true {
		t.Errorf("a loaded tool has the marks %v", marked)
	}
	if plain := ToMCPTool(tools.Tool{Name: "pages_list"}).Meta; len(plain) != 0 {
		t.Errorf("another tool has the marks %v", plain)
	}
}

func TestAToolThatIsNotListedStillAnswers(t *testing.T) {
	p := &ProviderBackend{Provider: unlisted{}}
	list, err := p.ListTools(t.Context(), Key{BotID: "b"})
	if err != nil || len(list) != 1 || list[0].Name != "new" {
		t.Fatalf("listed %v, %v", list, err)
	}
	res, err := p.CallTool(t.Context(), "", ToolCall{Name: "old"})
	if err != nil || res.Content[0].(*mcp.TextContent).Text != "old is gone" {
		t.Fatalf("got %+v, %v", res, err)
	}
}

type unlisted struct{}

func (unlisted) ToolsFor(context.Context, string) ([]tools.Tool, error) {
	say := func(text string) func(context.Context, tools.Call) (tools.Result, error) {
		return func(context.Context, tools.Call) (tools.Result, error) { return tools.Text(text), nil }
	}
	return []tools.Tool{{Name: "old", Unlisted: true, Handler: say("old is gone")}, {Name: "new", Handler: say("new")}}, nil
}
