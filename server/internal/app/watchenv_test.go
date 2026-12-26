package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"acorn/internal/domain"
	"acorn/internal/store"
)

// The bot of the watch calls the tool, although no session of it runs.
func TestWatchedTool(t *testing.T) {
	t.Parallel()
	up := mcp.NewServer(&mcp.Implementation{Name: "tracker", Version: "1"}, nil)
	up.AddTool(&mcp.Tool{Name: "list_issues", InputSchema: json.RawMessage(`{"type":"object"}`), Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}},
		func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "issue 7 is open"}}}, nil
		})
	srv := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return up }, nil))
	t.Cleanup(srv.Close)
	a, err := New(t.Context(), Options{DataDir: t.TempDir(), Sealer: store.NewDevSealer(), Full: true, AgentHome: t.TempDir(), RegistryURL: "-", SandboxMode: "off"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })
	bot, err := a.Bots.Create(t.Context(), domain.BotInput{Name: domain.Ptr("Ann"), Brain: &domain.Brain{Kind: "acp", AgentID: "x"}})
	if err != nil {
		t.Fatal(err)
	}
	conn := domain.Connection{ID: "c1", ConnectionInput: domain.ConnectionInput{Name: "Tracker", Transport: "http", URL: &srv.URL, BotIDs: []string{bot.ID}}}
	if err := a.Store.CreateConnection(t.Context(), conn); err != nil {
		t.Fatal(err)
	}
	out, err := watchEnv{a}.CallTool(t.Context(), bot.ID, conn.ID, "list_issues", nil)
	if err != nil || !strings.Contains(out, "issue 7 is open") {
		t.Errorf("%q %v", out, err)
	}
}

func TestWatchedCommand(t *testing.T) {
	t.Parallel()
	a, err := New(t.Context(), Options{DataDir: t.TempDir(), Sealer: store.NewDevSealer()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })
	bot, err := a.Bots.Create(t.Context(), domain.BotInput{Name: domain.Ptr("Ann"), Brain: &domain.Brain{Kind: "acp", AgentID: "x"}, Permissions: &domain.BotPermissions{Shell: true}})
	if err != nil {
		t.Fatal(err)
	}
	home, err := watchEnv{a}.BotHome(t.Context(), bot.ID)
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		command, out, err string
		limit             time.Duration
	}{
		"its output":                  {command: `echo "$ACORN_BOT_HANDLE"; pwd`, out: bot.Handle + "\n" + home + "\n"},
		"a fault":                     {command: "echo broken >&2; exit 3", err: "exit code 3: broken"},
		"a lot of warnings":           {command: "head -c 3000000 /dev/zero >&2; echo ok", out: "ok\n"},
		"no end of output":            {command: "yes", err: "more than 1 MB"},
		"output that ignores a limit": {command: "trap '' PIPE; while :; do head -c 100000 /dev/zero; done", err: "more than 1 MB"},
		"too slow, with a pipe":       {command: "sleep 300 | cat", err: "took too long", limit: 300 * time.Millisecond},
		"a child that stays":          {command: "sleep 300 & echo $! > child; echo ok", out: "ok\n"},
	} {
		t.Run(name, func(t *testing.T) {
			if c.limit == 0 {
				c.limit = 20 * time.Second
			}
			ctx, cancel := context.WithTimeout(t.Context(), c.limit)
			defer cancel()
			type answer struct {
				out string
				err error
			}
			done := make(chan answer, 1)
			go func() {
				out, err := watchEnv{a}.RunCommand(ctx, bot.ID, c.command)
				done <- answer{out, err}
			}()
			select {
			case r := <-done:
				if r.out != c.out || c.err == "" && r.err != nil || c.err != "" && (r.err == nil || !strings.Contains(r.err.Error(), c.err)) {
					t.Fatalf("%q %v", domain.Truncate(r.out, 200), r.err)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("the command does not end")
			}
		})
	}
	pid, err := os.ReadFile(filepath.Join(home, "child"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat("/proc/self"); err != nil {
		return
	}
	stat := []byte{}
	for range 200 {
		// A killed process can stay as a zombie until its new parent looks.
		if stat, err = os.ReadFile("/proc/" + strings.TrimSpace(string(pid)) + "/stat"); err != nil || strings.Contains(string(stat), ") Z ") {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Errorf("the child still runs: %s", stat)
}
