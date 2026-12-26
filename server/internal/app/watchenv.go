package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os/exec"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"acorn/internal/domain"
	"acorn/internal/gateway"
	"acorn/internal/mcpx"
	"acorn/internal/routines"
)

// watchEnv lets routine watches run commands in a bot's sandbox, read its
// home folder and call its connections through the gateway.
type watchEnv struct{ a *App }

var _ routines.WatchEnv = watchEnv{}

// maxCommandOutput is the most output a watched command may give.
const maxCommandOutput = 1 << 20

func (w watchEnv) BotHome(ctx context.Context, botID string) (string, error) {
	bot, err := w.a.Store.Bot(ctx, botID)
	if err != nil {
		return "", errors.New("the routine's bot is gone")
	}
	return w.a.Files.EnsureHome(bot.Handle)
}

// RunCommand runs `sh -c command` in the shell of the bot.
func (w watchEnv) RunCommand(ctx context.Context, botID, command string) (string, error) {
	bot, err := w.a.Store.Bot(ctx, botID)
	if err != nil {
		return "", errors.New("the routine's bot is gone")
	}
	if !bot.Permissions.Shell {
		return "", errors.New("the bot may not use the shell, so the command cannot run")
	}
	sh, err := w.a.Engine.Shell(bot)
	if err != nil {
		return "", err
	}
	cctx, stop := context.WithCancel(ctx)
	defer stop()
	// The shell can have children (a pipe, "x &"). They get the end with it, or
	// they would hold the output open and the watch would wait for ever.
	cmd := sh.Command(cctx, "/bin/sh", command)
	stdout, stderr := limitedBuffer{max: maxCommandOutput, full: stop}, limitedBuffer{max: 8 << 10, full: func() {}}
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err = cmd.Start(); err == nil {
		err = cmd.Wait()
		_ = cmd.Cancel() // children that the shell has left behind
	}
	if stdout.cut {
		return "", errors.New("the command gave more than 1 MB of output")
	}
	if ctx.Err() != nil {
		return "", errors.New("the command took too long and was stopped")
	}
	if err != nil && !errors.Is(err, exec.ErrWaitDelay) { // that one: only a child was still there
		msg := strings.TrimSpace(stderr.buf.String())
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			if msg == "" {
				return "", fmt.Errorf("the command ended with exit code %d", ee.ExitCode())
			}
			return "", fmt.Errorf("the command ended with exit code %d: %s", ee.ExitCode(), domain.Truncate(msg, 300))
		}
		return "", fmt.Errorf("the command could not run: %v", err)
	}
	return stdout.buf.String(), nil
}

// CallTool calls a connection's tool for the bot through the gateway, with
// its approvals, secrets and scrubbing.
func (w watchEnv) CallTool(ctx context.Context, botID, connectionID, tool string, args json.RawMessage) (string, error) {
	if w.a.Gateway == nil {
		return "", errors.New("connections are not available on this server")
	}
	res, err := w.a.Gateway.CallTool(gateway.WithoutWaiting(ctx), connectionID, mcpx.ToolCall{Name: tool, Args: args, Session: domain.ChatSession(botID)})
	if err != nil {
		return "", err
	}
	text := toolText(res)
	if res.IsError {
		if text == "" {
			text = "the tool failed"
		}
		return "", errors.New(domain.Truncate(text, 400))
	}
	return text, nil
}

// WebClient keeps a client to the websites that the user chose for the bot.
func (w watchEnv) WebClient(botID string, base *http.Client) *http.Client {
	return w.a.Sites.Client(botID, base)
}

func toolText(res *mcp.CallToolResult) string {
	if res == nil {
		return ""
	}
	var parts []string
	for _, c := range res.Content {
		switch v := c.(type) {
		case *mcp.TextContent:
			parts = append(parts, v.Text)
		case *mcp.EmbeddedResource:
			if v.Resource != nil && v.Resource.Text != "" {
				parts = append(parts, v.Resource.Text)
			}
		}
	}
	if len(parts) == 0 && res.StructuredContent != nil {
		if b, err := json.Marshal(res.StructuredContent); err == nil {
			parts = append(parts, string(b))
		}
	}
	return strings.Join(parts, "\n")
}

// limitedBuffer keeps at most max bytes and calls full when more come. The
// buffer is a field and not embedded: with its ReadFrom, os/exec would write
// past the limit.
type limitedBuffer struct {
	buf  bytes.Buffer
	max  int
	cut  bool
	full func()
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	keep := p[:min(len(p), b.max-b.buf.Len())]
	b.buf.Write(keep)
	if len(keep) < len(p) && !b.cut {
		b.cut = true
		b.full()
	}
	return len(p), nil
}
