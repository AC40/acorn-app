package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"acorn/internal/domain"
	"acorn/internal/mcpx"
)

// A connection that takes long to start must not stop the others.
func TestIdleCheckDoesNotWaitForAConnection(t *testing.T) {
	h := newHarness(t, "")
	go h.svc.Test(context.Background(), program("slow", "sleep", "60"))
	for h.svc.upstreamStarting("slow") == nil {
		time.Sleep(time.Millisecond)
	}
	done := make(chan struct{})
	go func() { h.svc.closeIdle(); close(done) }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Error("the check waits for the connection")
	}
}

func (s *Service) upstreamStarting(id string) *start {
	s.mu.Lock()
	u := s.upstreams[id]
	s.mu.Unlock()
	if u == nil {
		return nil
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.starting
}

// The answer to a question can take longer than a session lives, and what the
// bot may use can change meanwhile.
func TestSessionEndsWhileTheUserIsAsked(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	h := newHarness(t, "")
	conn, echoLog, dangerLog := stdioConn(t, "c9")
	h.conns["c9"] = conn
	meanwhile := func() {}
	h.svc.hooks.Approve = func(context.Context, ApprovalInput) (bool, string) { meanwhile(); return true, "" }
	cs := h.client(t, ctx, "bot1", "c9")
	meanwhile = func() {
		h.svc.opts.IdleTimeout = time.Nanosecond
		h.svc.closeIdle()
		h.svc.opts.IdleTimeout = time.Hour
	}
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "echo", Arguments: map[string]any{"text": "later"}})
	if err != nil || res.IsError {
		t.Fatalf("%v %s", err, allText(res))
	}
	if b, _ := os.ReadFile(echoLog); string(b) != "later" {
		t.Errorf("got %q", b)
	}
	meanwhile = func() { h.mu.Lock(); delete(h.conns, "c9"); h.mu.Unlock() }
	res, err = cs.CallTool(ctx, &mcp.CallToolParams{Name: "danger", Arguments: map[string]any{}})
	if err != nil || !res.IsError || !strings.Contains(allText(res), "not available") {
		t.Fatalf("%v %s", err, allText(res))
	}
	if _, err := os.Stat(dangerLog); err == nil {
		t.Error("a connection that was taken away ran")
	}
}

// A call can take longer than an unused session lives.
func TestIdleCheckLeavesARunningCall(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	running, goOn := make(chan struct{}), make(chan struct{})
	up := mcp.NewServer(&mcp.Implementation{Name: "slow", Version: "1"}, nil)
	up.AddTool(&mcp.Tool{Name: "work", InputSchema: json.RawMessage(`{"type":"object"}`)},
		func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			close(running)
			<-goOn
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "finished"}}}, nil
		})
	srv := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return up }, nil))
	t.Cleanup(srv.Close)
	h := newHarness(t, "")
	h.conns["c1"] = httpConn("c1", srv.URL)
	h.svc.opts.IdleTimeout = time.Nanosecond
	go func() {
		<-running
		h.svc.closeIdle()
		close(goOn)
	}()
	res, err := h.svc.CallTool(ctx, "c1", mcpx.ToolCall{Name: "work", Session: domain.ChatSession("bot1")})
	if err != nil || res.IsError || !strings.Contains(allText(res), "finished") {
		t.Errorf("%v %s", err, allText(res))
	}
}

// pidOf waits for the process number that a program writes to a file.
func pidOf(t *testing.T, file string) int {
	t.Helper()
	for range 1000 {
		if b, _ := os.ReadFile(file); strings.HasSuffix(string(b), "\n") {
			pid, _ := strconv.Atoi(strings.TrimSpace(string(b)))
			return pid
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("the program did not start")
	return 0
}

// A connection that is removed while it starts must not leave a program
// behind, whoever waits for it.
func TestRemovedWhileItStarts(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	h := newHarness(t, "")
	pidFile := filepath.Join(t.TempDir(), "pid")
	conn := program("c1", "sh", "-c", "echo $$ >> "+pidFile+"; exec sleep 60")
	u := h.svc.upstream(conn)
	failed := make(chan error, 2)
	for range 2 {
		go func() { _, _, err := h.svc.open(ctx, "bot1", conn); failed <- err }()
	}
	pid := pidOf(t, pidFile)
	h.svc.Invalidate("c1") // the harness does not know c1: it is gone
	for range 2 {
		if err := <-failed; !errors.Is(err, ErrNotFound) {
			t.Errorf("a waiting call got %v", err)
		}
	}
	if _, err := u.ensure(ctx); err != errClosed {
		t.Errorf("a removed connection started again: %v", err)
	}
	h.svc.Close()
	if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
		t.Errorf("the program still runs: %v", err)
	}
	if n := strings.Count(string(must(os.ReadFile(pidFile))), "\n"); n != 1 {
		t.Errorf("the program started %d times", n)
	}
}

func must(b []byte, err error) []byte {
	if err != nil {
		panic(err)
	}
	return b
}

// The children of a connection's program (npx starts node, node starts a
// browser) end with the server.
func TestCloseEndsTheChildrenOfAProgram(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	h := newHarness(t, "")
	conn, _, _ := stdioConn(t, "c1")
	pidFile := filepath.Join(t.TempDir(), "pid")
	server := *conn.Command
	conn.Command, conn.Args = domain.Ptr("sh"), []string{"-c", "sleep 60 >/dev/null 2>&1 & echo $! > " + pidFile + "; exec " + server}
	if st := h.svc.Test(ctx, conn); st.State != "ok" {
		t.Fatalf("%+v", st)
	}
	pid := pidOf(t, pidFile)
	h.svc.Close()
	if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
		t.Errorf("the child still runs: %v", err)
	}
}

// A program that has to be killed when its session ends did not crash.
func TestIdleEndIsNoError(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	h := newHarness(t, "")
	conn, _, _ := stdioConn(t, "c1")
	server := *conn.Command
	conn.Command, conn.Args = domain.Ptr("sh"), []string{"-c", server + "; exec sleep 60"}
	if st := h.svc.Test(ctx, conn); st.State != "ok" {
		t.Fatalf("%+v", st)
	}
	u := h.svc.upstream(conn)
	ses, _ := u.ensure(ctx)
	h.svc.opts.IdleTimeout = time.Nanosecond
	h.svc.closeIdle()
	u.watch(ses)
	h.svc.tell("c1", Status{State: "unknown"})
	h.status(t, "c1", "unknown")
	h.mu.Lock()
	defer h.mu.Unlock()
	if all := h.statuses["c1"]; len(all) != 2 {
		t.Errorf("%+v", all)
	}
}

func TestToolListFailureIsReported(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	up := mcp.NewServer(&mcp.Implementation{Name: "half", Version: "1"}, nil)
	up.AddTool(&mcp.Tool{Name: "x", InputSchema: json.RawMessage(`{"type":"object"}`)}, nil)
	var starts atomic.Int32
	up.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			if method == "tools/list" {
				starts.Add(1)
				return nil, errors.New("the tool index is damaged for " + secrets["PW"])
			}
			return next(ctx, method, req)
		}
	})
	srv := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return up }, nil))
	t.Cleanup(srv.Close)
	h := newHarness(t, "")
	conn := httpConn("c1", srv.URL, domain.NameValue{Name: "X-Key", SecretRef: domain.Ptr("PW")})
	if st := h.svc.Test(ctx, conn); st.State != "error" || !strings.Contains(st.Error, "the tool index is damaged for [secret:PW]") {
		t.Fatalf("%+v", st)
	}
	// The next call comes too early for another try, and hears the same reason.
	if _, _, err := h.svc.open(ctx, "bot1", conn); err == nil || !strings.Contains(err.Error(), "the tool index is damaged") {
		t.Errorf("second start: %v", err)
	}
	if n := starts.Load(); n != 1 {
		t.Errorf("%d starts", n)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.statuses["c1"]) > 1 {
		t.Errorf("another status replaced the reason: %+v", h.statuses["c1"])
	}
}

func TestStatusesArriveInOrder(t *testing.T) {
	h := newHarness(t, "")
	for i := range 200 {
		h.svc.tell("c1", Status{State: "error", Error: strconv.Itoa(i)})
	}
	h.svc.tell("c1", Status{State: "ok"})
	h.status(t, "c1", "ok")
	h.mu.Lock()
	defer h.mu.Unlock()
	for i, st := range h.statuses["c1"][:200] {
		if st.Error != strconv.Itoa(i) {
			t.Fatalf("status %d arrived at place %s", i, st.Error)
		}
	}
}
