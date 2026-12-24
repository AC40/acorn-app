package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"acorn/internal/acp"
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

// RunCommand runs `sh -c command` the way the bot's own shell runs: in its
// home folder, with its PATH, inside its sandbox (when the sandbox is on).
func (w watchEnv) RunCommand(ctx context.Context, botID, command string) (string, error) {
	bot, err := w.a.Store.Bot(ctx, botID)
	if err != nil {
		return "", errors.New("the routine's bot is gone")
	}
	if !bot.Permissions.Shell {
		return "", errors.New("the bot may not use the shell, so the command cannot run")
	}
	home, err := w.a.Files.EnsureHome(bot.Handle)
	if err != nil {
		return "", err
	}
	path := w.a.Files.BinDir(bot.Handle) + string(os.PathListSeparator) + os.Getenv("PATH")
	path = BinDir(w.a.Opts.DataDir) + string(os.PathListSeparator) + path
	shell := "/bin/sh"
	args := []string{"-c", command}
	if w.a.Sandbox != nil {
		if wrap := w.a.Sandbox.For(w.a.Files.BotDir(bot.Handle)); wrap != nil {
			shell, args = wrap(shell, args)
		}
	}
	cmd := exec.CommandContext(ctx, shell, args...)
	cmd.Dir = home
	cmd.Env = acp.BuildEnv(os.Environ(), map[string]string{"HOME": home, "PATH": path,
		"ACORN_BOT_ID": bot.ID, "ACORN_BOT_HANDLE": bot.Handle})
	var stdout, stderr limitedBuffer
	stdout.max, stderr.max = maxCommandOutput, 8<<10
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err = cmd.Run()
	if ctx.Err() != nil {
		return "", errors.New("the command took too long and was stopped")
	}
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			if msg == "" {
				return "", fmt.Errorf("the command ended with exit code %d", ee.ExitCode())
			}
			return "", fmt.Errorf("the command ended with exit code %d: %s", ee.ExitCode(), domain.Truncate(msg, 300))
		}
		return "", fmt.Errorf("the command could not run: %v", err)
	}
	if stdout.cut {
		return "", errors.New("the command gave more than 1 MB of output")
	}
	return stdout.String(), nil
}

// CallTool calls a connection's tool for the bot through the gateway, with
// its approvals, secrets and scrubbing.
func (w watchEnv) CallTool(ctx context.Context, botID, connectionID, tool string, args json.RawMessage) (string, error) {
	if w.a.Gateway == nil {
		return "", errors.New("connections are not available on this server")
	}
	res, err := w.a.Gateway.CallTool(gateway.WithoutWaiting(ctx), mcpx.Key{BotID: botID, Sub: connectionID}, mcpx.ToolCall{Name: tool, Args: args})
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

// limitedBuffer keeps at most max bytes.
type limitedBuffer struct {
	bytes.Buffer
	max int
	cut bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	n := len(p)
	if room := b.max - b.Len(); room < len(p) {
		b.cut = true
		if room > 0 {
			b.Buffer.Write(p[:room])
		}
		return n, nil
	}
	b.Buffer.Write(p)
	return n, nil
}
