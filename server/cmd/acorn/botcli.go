package main

// Commands that run inside a bot's shell or agent process: they talk to the
// server with the bot token from ACORN_URL / ACORN_BOT_TOKEN.

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"text/tabwriter"

	"acorn/internal/mcpx"
	"acorn/internal/secretrun"
)

type multiFlag []string

func (m *multiFlag) String() string     { return strings.Join(*m, ", ") }
func (m *multiFlag) Set(v string) error { *m = append(*m, v); return nil }

// cmdMCPBridge: acorn mcp-bridge --url URL [--header "K: V"]...
// Bridges a stdio MCP client (an agent without HTTP MCP) to an HTTP endpoint.
func cmdMCPBridge(args []string) error {
	fs := flag.NewFlagSet("mcp-bridge", flag.ExitOnError)
	url := fs.String("url", "", "MCP endpoint (Streamable HTTP)")
	var headers multiFlag
	fs.Var(&headers, "header", `extra header "Name: value" (repeatable)`)
	fs.Parse(args)
	if *url == "" {
		return errors.New("mcp-bridge needs --url")
	}
	token := ""
	h := http.Header{}
	for _, raw := range headers {
		k, v, ok := strings.Cut(raw, ":")
		if !ok {
			return fmt.Errorf("--header %q: use \"Name: value\"", raw)
		}
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		if strings.EqualFold(k, "Authorization") {
			if t, ok := strings.CutPrefix(v, "Bearer "); ok {
				token = strings.TrimSpace(t)
				continue
			}
		}
		h.Add(k, v)
	}
	if token == "" {
		token = os.Getenv("ACORN_BOT_TOKEN")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return mcpx.RunBridge(ctx, *url, token, h, os.Stdin, os.Stdout, os.Stderr)
}

func botEnv() (url, token string, err error) {
	url, token = os.Getenv("ACORN_URL"), os.Getenv("ACORN_BOT_TOKEN")
	if url == "" || token == "" {
		return "", "", errors.New("this command runs inside a bot's shell: ACORN_URL and ACORN_BOT_TOKEN are not set")
	}
	return url, token, nil
}

// cmdSecret: acorn secret run --env VAR=NAME -- cmd... | acorn secret list
func cmdSecret(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: acorn secret run --env VAR=NAME -- <command> [args]  |  acorn secret list")
	}
	switch args[0] {
	case "list", "ls":
		url, token, err := botEnv()
		if err != nil {
			return err
		}
		list, err := (&secretrun.Client{ServerURL: url, Token: token}).List(context.Background())
		if err != nil {
			return err
		}
		if len(list) == 0 {
			fmt.Println("No secrets are available to this bot.")
			return nil
		}
		tw := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "NAME\tLABEL\tDESCRIPTION")
		for _, x := range list {
			fmt.Fprintf(tw, "%s\t%s\t%s\n", x.Name, x.Label, x.Description)
		}
		return tw.Flush()
	case "run":
		fs := flag.NewFlagSet("secret run", flag.ExitOnError)
		var envs multiFlag
		fs.Var(&envs, "env", "VAR=SECRET_NAME (repeatable)")
		fs.Parse(args[1:])
		argv := fs.Args()
		if len(argv) > 0 && argv[0] == "--" {
			argv = argv[1:]
		}
		m, err := secretrun.ParseEnvFlags(envs)
		if err != nil {
			return err
		}
		url, token, err := botEnv()
		if err != nil {
			return err
		}
		code, err := secretrun.Run(context.Background(), secretrun.Options{ServerURL: url, BotToken: token, Env: m, Argv: argv})
		if err != nil {
			fmt.Fprintln(os.Stderr, "acorn secret run: "+err.Error())
			if code == 0 {
				code = 1
			}
		}
		os.Exit(code)
	}
	return fmt.Errorf("unknown secret command %q: use run or list", args[0])
}

// cmdHook: acorn hook codex
// Codex runs it before each of its own tools (see agents.codexHooks). It asks
// the server and waits for the answer. Exit code 2 stops the tool, with the
// reason on stderr; everything that goes wrong stops it too.
func cmdHook(args []string, stdin io.Reader, stderr io.Writer) int {
	stop := func(format string, a ...any) int {
		fmt.Fprintf(stderr, format+"\n", a...)
		return 2
	}
	if len(args) != 1 || args[0] != "codex" {
		return stop("usage: acorn hook codex")
	}
	raw, err := io.ReadAll(io.LimitReader(stdin, 16<<20))
	if err != nil {
		return stop("Acorn could not read the call: %v", err)
	}
	var in struct {
		Tool  string          `json:"tool_name"`
		Input json.RawMessage `json:"tool_input"`
		ID    string          `json:"tool_use_id"`
		Cwd   string          `json:"cwd"`
	}
	if err := json.Unmarshal(raw, &in); err != nil || in.Tool == "" {
		return stop("Acorn could not read the call.")
	}
	url, token, err := botEnv()
	if err != nil {
		return stop("This session may not use tools.")
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	c := &secretrun.Client{ServerURL: url, Token: token}
	ok, reason, err := c.ToolCheck(ctx, secretrun.ToolCall{Tool: in.Tool, Input: in.Input, ID: in.ID, Cwd: in.Cwd})
	if err != nil {
		return stop("Acorn could not check this action, so it did not run: %v", err)
	}
	if !ok {
		if reason == "" {
			reason = "The user did not allow this action."
		}
		return stop("%s", reason)
	}
	return 0
}
