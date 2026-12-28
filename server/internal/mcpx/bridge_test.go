package mcpx

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func bridgeTo(ctx context.Context, url, token string) (in io.WriteCloser, out io.Reader, done <-chan error) {
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	ended := make(chan error, 1)
	go func() {
		err := RunBridge(ctx, url, token, nil, inR, outW, io.Discard)
		outW.Close()
		ended <- err
	}()
	return inW, outR, ended
}

func agentOver(t *testing.T, ctx context.Context, url, token string) (*mcp.ClientSession, <-chan error) {
	t.Helper()
	in, out, done := bridgeTo(ctx, url, token)
	c := mcp.NewClient(&mcp.Implementation{Name: "stdio-agent", Version: "1"}, nil)
	cs, err := c.Connect(ctx, &mcp.IOTransport{Reader: io.NopCloser(out), Writer: in}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return cs, done
}

func echoes(ctx context.Context, cs *mcp.ClientSession, bot string, n int) error {
	errs := make(chan error, n)
	for i := range n {
		go func() {
			text := strings.Repeat("x", i)
			res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "echo", Arguments: map[string]any{"text": text}})
			if err == nil && res.Content[0].(*mcp.TextContent).Text != bot+":"+text {
				err = errors.New("wrong echo")
			}
			errs <- err
		}()
	}
	var all error
	for range n {
		all = errors.Join(all, <-errs)
	}
	return all
}

func TestBridge(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	srv, _ := newTestServer(t)
	cs, done := agentOver(t, ctx, srv.URL+"/mcp/bots/bot7", "tok-bot7")
	lt, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(lt.Tools) != 4 {
		t.Fatalf("tools via bridge: %d", len(lt.Tools))
	}
	if err := echoes(ctx, cs, "bot7", 5); err != nil {
		t.Fatal(err)
	}
	cs.Close()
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
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	srv, _ := newTestServer(t)
	var out strings.Builder
	if err := RunBridge(ctx, srv.URL+"/mcp/bots/bot1", "wrong", nil, strings.NewReader(initialize), &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `"id":1`) || !strings.Contains(out.String(), "rejected the bot token") {
		t.Fatalf("want JSON-RPC error, got %s", out.String())
	}
}

const initialize = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"x","version":"1"}}}` + "\n"

func TestBridgeRenewsALostSession(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	var h atomic.Pointer[http.ServeMux]
	var inits atomic.Int32
	restart := func() {
		mux := http.NewServeMux()
		mux.Handle("/mcp/bots/{botId}", NewHandler(&testProvider{}, testAuth, Options{}))
		h.Store(mux)
	}
	restart()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.Header.Get("Mcp-Session-Id") == "" {
			inits.Add(1)
		}
		h.Load().ServeHTTP(w, r)
	}))
	defer srv.Close()
	defer cancel()
	cs, _ := agentOver(t, ctx, srv.URL+"/mcp/bots/bot7", "tok-bot7")
	if err := echoes(ctx, cs, "bot7", 1); err != nil {
		t.Fatal(err)
	}
	inits.Store(0)
	for range 2 {
		restart()
		if err := echoes(ctx, cs, "bot7", 8); err != nil {
			t.Fatal(err)
		}
	}
	if n := inits.Load(); n != 2 {
		t.Errorf("%d sessions were opened, want 2: calls at the same time share the new one", n)
	}
}

func fakeServer(t *testing.T, rest http.HandlerFunc) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.Header.Get("Mcp-Session-Id") == "" {
			w.Header().Set("Mcp-Session-Id", "s1")
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2025-06-18"}}`)
			return
		}
		rest(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestBridgeAnswersACallWhoseStreamBroke(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	srv := fakeServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/progress\"}\n\ndata: {\"jsonrpc\":\"2.0\",\"id\":2,\"res")
	})
	in, out, _ := bridgeTo(ctx, srv.URL, "t")
	defer in.Close()
	lines := bufio.NewScanner(out)
	go io.WriteString(in, initialize+`{"jsonrpc":"2.0","id":2,"method":"tools/call"}`+"\n")
	for lines.Scan() {
		var m struct {
			ID    int
			Error *struct{ Message string }
		}
		if err := json.Unmarshal(lines.Bytes(), &m); err != nil {
			t.Fatal(err)
		}
		if m.ID == 2 {
			if m.Error == nil || !strings.Contains(m.Error.Message, "broke off") {
				t.Fatalf("%s", lines.Text())
			}
			return
		}
	}
	t.Fatal("the call got no answer")
}

func TestBridgePausesWhenTheServerEndsTheStreamAtOnce(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var gets atomic.Int32
	first := make(chan struct{})
	var once sync.Once
	srv := fakeServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			gets.Add(1)
			w.Header().Set("Content-Type", "text/event-stream")
			once.Do(func() { close(first) })
		}
	})
	in, out, _ := bridgeTo(ctx, srv.URL, "t")
	defer in.Close()
	go io.Copy(io.Discard, out)
	go io.WriteString(in, initialize)
	<-first
	time.Sleep(200 * time.Millisecond)
	if n := gets.Load(); n > 1 {
		t.Fatalf("%d requests without a pause", n)
	}
}

func TestBridgeSendsNothingBeforeInitializeIsAnswered(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	sessions := make(chan string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(string(body), `"initialize"`) {
			time.Sleep(50 * time.Millisecond)
			w.Header().Set("Mcp-Session-Id", "s1")
			fmt.Fprint(w, `{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2025-06-18"}}`)
			return
		}
		sessions <- r.Header.Get("Mcp-Session-Id")
		fmt.Fprint(w, `{"jsonrpc":"2.0","id":2,"result":{}}`)
	}))
	defer srv.Close()
	in := strings.NewReader(initialize + `{"jsonrpc":"2.0","id":2,"method":"tools/list"}` + "\n")
	if err := RunBridge(ctx, srv.URL, "t", nil, in, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	if s := <-sessions; s != "s1" {
		t.Fatalf("the second message went out with the session %q", s)
	}
}
