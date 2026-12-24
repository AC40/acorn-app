// Package secretrun is the logic of `acorn secret run` and `acorn secret
// list`, used by bots in their shell:
//
//	acorn secret run --env GITHUB_TOKEN=GITHUB_TOKEN -- gh repo list
//
// The values come from the Acorn server (bot token auth), go only into the
// environment of the command, and are removed from its stdout and stderr.
package secretrun

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"sort"
	"strings"
	"syscall"
	"time"

	"acorn/internal/vault"
)

// APIError is an error answer of the Acorn server.
type APIError struct {
	Status  int    `json:"-"`
	Code    string `json:"code"`
	Message string `json:"message"`
	Hint    string `json:"hint"`
}

func (e *APIError) Error() string {
	if e.Hint != "" {
		return e.Message + " " + e.Hint
	}
	return e.Message
}

// Client talks to the internal secrets API with a bot token.
type Client struct {
	ServerURL string
	Token     string
	HTTP      *http.Client
	// Command is shown on the approval card (what the secrets are for).
	Command string
}

func (c *Client) http() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	// Resolving may wait for the user to approve. How long is their setting
	// ("until answered" too), so the server decides, not a limit here.
	return &http.Client{}
}

func (c *Client) do(ctx context.Context, method, path string, body any, out any) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(c.ServerURL, "/")+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	if g := os.Getenv("ACORN_GROUP_ID"); g != "" {
		// A shell of the bot's session in a group chat: the approval card
		// goes to the group.
		req.Header.Set("X-Acorn-Group", g)
	}
	if id := os.Getenv("ACORN_SIDE_ID"); id != "" {
		req.Header.Set("X-Acorn-Side", id)
	}
	if id := os.Getenv("ACORN_ROUTINE_ID"); id != "" {
		req.Header.Set("X-Acorn-Routine", id) // a shell of a routine run beside the chat
	}
	if t := os.Getenv("ACORN_TASK_ID"); t != "" {
		req.Header.Set("X-Acorn-Task", t) // the same for a background task
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http().Do(req)
	if err != nil {
		return &APIError{Code: "unreachable", Message: "The Acorn server could not be reached: " + err.Error() + ".", Hint: "Check ACORN_URL."}
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode >= 300 {
		var e struct {
			Error *APIError `json:"error"`
		}
		if json.Unmarshal(data, &e) == nil && e.Error != nil && e.Error.Message != "" {
			e.Error.Status = resp.StatusCode
			return e.Error
		}
		ae := &APIError{Status: resp.StatusCode, Code: "http_error", Message: fmt.Sprintf("The Acorn server answered HTTP %d.", resp.StatusCode)}
		if resp.StatusCode == http.StatusUnauthorized {
			ae.Code, ae.Message, ae.Hint = "unauthorized", "The Acorn server did not accept the bot token.", "Check ACORN_BOT_TOKEN."
		}
		return ae
	}
	if out != nil {
		if err := json.Unmarshal(data, out); err != nil {
			return fmt.Errorf("the Acorn server sent an answer that could not be read: %w", err)
		}
	}
	return nil
}

// Resolve returns the values of the named secrets.
// POST /api/internal/secrets/resolve {"names":[...]} → {"values":{NAME:value}}.
func (c *Client) Resolve(ctx context.Context, names []string) (map[string]string, error) {
	var out struct {
		Values map[string]string `json:"values"`
	}
	body := map[string]any{"names": names}
	if c.Command != "" {
		body["command"] = c.Command
	}
	if err := c.do(ctx, http.MethodPost, "/api/internal/secrets/resolve", body, &out); err != nil {
		return nil, err
	}
	var missing []string
	for _, n := range names {
		if _, ok := out.Values[n]; !ok {
			missing = append(missing, n)
		}
	}
	if len(missing) > 0 {
		return nil, &APIError{Code: "secret_not_found", Message: "These secrets are not available: " + strings.Join(missing, ", ") + ".", Hint: "Run `acorn secret list` to see the names you can use."}
	}
	return out.Values, nil
}

// SecretInfo is one secret the bot may use (never the value).
type SecretInfo struct {
	Name        string `json:"name"`
	Label       string `json:"label,omitempty"`
	Description string `json:"description,omitempty"`
}

// List returns the secrets the bot may use.
// GET /api/internal/secrets → [Secret] or {"secrets":[Secret]}; items may
// be objects with a name or plain strings.
func (c *Client) List(ctx context.Context) ([]SecretInfo, error) {
	var raw json.RawMessage
	if err := c.do(ctx, http.MethodGet, "/api/internal/secrets", nil, &raw); err != nil {
		return nil, err
	}
	raw = bytes.TrimSpace(raw)
	if len(raw) > 0 && raw[0] == '{' {
		var w struct {
			Secrets json.RawMessage `json:"secrets"`
		}
		if err := json.Unmarshal(raw, &w); err != nil {
			return nil, err
		}
		raw = w.Secrets
	}
	var items []json.RawMessage
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &items); err != nil {
			return nil, err
		}
	}
	out := make([]SecretInfo, 0, len(items))
	for _, it := range items {
		var s SecretInfo
		var name string
		if json.Unmarshal(it, &name) == nil {
			s.Name = name
		} else if err := json.Unmarshal(it, &s); err != nil {
			return nil, err
		}
		if s.Name != "" {
			out = append(out, s)
		}
	}
	return out, nil
}

// ListSecrets is List as a plain function.
func ListSecrets(ctx context.Context, serverURL, botToken string) ([]SecretInfo, error) {
	return (&Client{ServerURL: serverURL, Token: botToken}).List(ctx)
}

// Options for Run.
type Options struct {
	ServerURL string
	BotToken  string
	// Env maps environment variable → secret name.
	Env  map[string]string
	Argv []string
	// Stdin, Stdout, Stderr default to the process's own.
	Stdin          io.Reader
	Stdout, Stderr io.Writer
	// Dir is the working folder. Default: current folder.
	Dir    string
	Client *http.Client
}

// RunWithSecrets resolves the secrets, runs argv with them in its
// environment, streams stdout/stderr with the values hidden, and returns
// the command's exit code. envMap maps VAR → secret NAME.
func RunWithSecrets(ctx context.Context, serverURL, botToken string, envMap map[string]string, argv []string) (int, error) {
	return Run(ctx, Options{ServerURL: serverURL, BotToken: botToken, Env: envMap, Argv: argv})
}

// Run is RunWithSecrets with options. The exit code is 127 when the command
// is not found and 128+N when a signal N ended it. On errors before the
// command starts, the code is 1 and err says why.
func Run(ctx context.Context, o Options) (int, error) {
	if len(o.Argv) == 0 {
		return 2, errors.New("no command given: use acorn secret run --env VAR=NAME -- <command> [args]")
	}
	if o.Stdin == nil {
		o.Stdin = os.Stdin
	}
	if o.Stdout == nil {
		o.Stdout = os.Stdout
	}
	if o.Stderr == nil {
		o.Stderr = os.Stderr
	}
	names := map[string]bool{}
	for v, n := range o.Env {
		if v == "" || strings.ContainsAny(v, "= \x00") {
			return 2, fmt.Errorf("%q is not a valid environment variable name", v)
		}
		names[n] = true
	}
	list := make([]string, 0, len(names))
	for n := range names {
		list = append(list, n)
	}
	sort.Strings(list)
	values := map[string]string{}
	if len(list) > 0 {
		c := &Client{ServerURL: o.ServerURL, Token: o.BotToken, HTTP: o.Client, Command: strings.Join(o.Argv, " ")}
		var err error
		values, err = c.Resolve(ctx, list)
		if err != nil {
			return 1, err
		}
	}

	path, err := exec.LookPath(o.Argv[0])
	if err != nil {
		return 127, fmt.Errorf("command not found: %s", o.Argv[0])
	}
	cmd := exec.Command(path, o.Argv[1:]...)
	cmd.Dir = o.Dir
	env := os.Environ()
	for v, n := range o.Env {
		env = append(env, v+"="+values[n])
	}
	cmd.Env = env
	cmd.Stdin = o.Stdin
	sc := vault.NewScrubber(values)
	stdout := sc.Writer(o.Stdout)
	stderr := sc.Writer(o.Stderr)
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		return 126, fmt.Errorf("could not start %s: %w", o.Argv[0], err)
	}

	// Pass Ctrl-C and stop requests on to the command; cancel kills it.
	sigs := make(chan os.Signal, 4)
	signal.Notify(sigs, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(sigs)
	done := make(chan struct{})
	go func() {
		for {
			select {
			case s := <-sigs:
				cmd.Process.Signal(s)
			case <-ctx.Done():
				cmd.Process.Signal(syscall.SIGTERM)
				select {
				case <-done:
				case <-time.After(5 * time.Second):
					cmd.Process.Kill()
				}
				return
			case <-done:
				return
			}
		}
	}()
	werr := cmd.Wait()
	close(done)
	stdout.Close()
	stderr.Close()
	if werr == nil {
		return 0, nil
	}
	var ee *exec.ExitError
	if errors.As(werr, &ee) {
		if ws, ok := ee.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			return 128 + int(ws.Signal()), nil
		}
		return ee.ExitCode(), nil
	}
	return 1, werr
}

// ParseEnvFlags parses "VAR=NAME" values (from --env flags). A bare "NAME"
// means VAR=NAME.
func ParseEnvFlags(flags []string) (map[string]string, error) {
	out := map[string]string{}
	for _, f := range flags {
		v, n, ok := strings.Cut(f, "=")
		if !ok {
			v, n = f, f
		}
		v, n = strings.TrimSpace(v), strings.TrimSpace(n)
		if v == "" || n == "" {
			return nil, fmt.Errorf("--env %q: use VAR=SECRET_NAME", f)
		}
		out[v] = n
	}
	return out, nil
}

// ToolCheck asks the server whether an agent may use one of its own tools.
// It waits for the user when they have to decide.
// POST /api/internal/tools/check.
func (c *Client) ToolCheck(ctx context.Context, call any) (allowed bool, reason string, err error) {
	var out struct {
		Allowed bool   `json:"allowed"`
		Reason  string `json:"reason"`
	}
	err = c.do(ctx, http.MethodPost, "/api/internal/tools/check", call, &out)
	return out.Allowed && err == nil, out.Reason, err
}
