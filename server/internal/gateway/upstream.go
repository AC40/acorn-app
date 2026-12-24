package gateway

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"acorn/internal/vault"
)

// upstream is the MCP client for one connection.
type upstream struct {
	svc *Service
	id  string

	mu          sync.Mutex
	conn        Connection
	fingerprint string
	session     *mcp.ClientSession
	tools       []*mcp.Tool
	status      Status
	stderr      *tailBuffer
	cmd         *exec.Cmd // the stdio process, if any
	lastUsed    time.Time
	failures    int
	nextTry     time.Time
	lastHTTP    *httpObservation
	// secrets holds the resolved values of the connection's own settings
	// (headers, env), so they are scrubbed from results too.
	secrets map[string]string
	closed  bool
	// idle is a session the janitor closed on purpose (not a crash).
	idle *mcp.ClientSession
}

type httpObservation struct {
	mu        sync.Mutex
	status    int
	challenge []string
}

func (o *httpObservation) set(resp *http.Response) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.status = resp.StatusCode
	o.challenge = resp.Header.Values("WWW-Authenticate")
}

func (o *httpObservation) get() (int, []string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.status, o.challenge
}

func fingerprint(c Connection) string {
	b, _ := json.Marshal(c)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// session returns a live client session, starting the connection if
// needed. force skips the restart back-off (used by Test).
func (u *upstream) ensure(ctx context.Context, force bool) (*mcp.ClientSession, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.lastUsed = time.Now()
	if u.session != nil {
		return u.session, nil
	}
	if !force && u.failures > 0 && time.Now().Before(u.nextTry) {
		return nil, &HumanError{Message: u.status.Error, Hint: u.status.Hint, State: u.status.State}
	}
	cs, err := u.connectLocked(ctx)
	if err != nil {
		u.failures++
		backoff := time.Duration(1<<min(u.failures-1, 5)) * time.Second
		u.nextTry = time.Now().Add(backoff)
		he := u.humanize(err)
		u.setStatusLocked(Status{State: he.State, Auth: u.authKind(), Error: he.Message, Hint: he.Hint})
		return nil, he
	}
	u.failures = 0
	u.session = cs
	go u.watch(cs)
	if err := u.refreshToolsLocked(ctx); err != nil {
		he := u.humanize(err)
		u.setStatusLocked(Status{State: "error", Auth: u.authKind(), Error: he.Message, Hint: he.Hint})
		cs.Close()
		u.session = nil
		return nil, he
	}
	return cs, nil
}

// watch notices when the session ends (process crashed, server closed).
func (u *upstream) watch(cs *mcp.ClientSession) {
	err := cs.Wait()
	u.mu.Lock()
	defer u.mu.Unlock()
	switch {
	case u.session == cs:
		u.session = nil
	case u.session != nil:
		return // a new session already runs
	}
	// u.session is nil here. markBroken may have cleared it first (a call
	// noticed the crash before this watcher did): still report the crash.
	if u.closed || u.idle == cs {
		return
	}
	clean := err == nil || errors.Is(err, mcp.ErrConnectionClosed) || errors.Is(err, io.EOF)
	if u.cmd != nil && u.cmd.ProcessState != nil && !u.cmd.ProcessState.Success() {
		clean = false // it crashed or was killed
	}
	if !clean {
		u.svc.logf("connection %s ended: %v", u.id, err)
	}
	st := u.status
	if clean && st.State == "ok" {
		// The server exited on its own while idle (many stdio servers do). It
		// starts again on the next call: not an error. Keep its tool list.
		st.Error = ""
		st.Hint = ""
		u.setStatusLocked(st)
		return
	}
	msg := "The connection stopped. It starts again on the next call."
	if tail := u.stderrTail(); tail != "" {
		msg += " Last output: " + tail
	}
	st.State = "error"
	st.Error = msg
	st.Hint = ""
	u.setStatusLocked(st)
}

func (u *upstream) close() {
	u.mu.Lock()
	u.closed = true
	cs := u.session
	u.session = nil
	u.mu.Unlock()
	if cs != nil {
		cs.Close()
	}
}

// markBroken drops a session after a transport failure, so the next call
// reconnects.
func (u *upstream) markBroken(cs *mcp.ClientSession) {
	u.mu.Lock()
	if u.session == cs {
		u.session = nil
	}
	u.mu.Unlock()
	cs.Close()
}

func (u *upstream) authKind() string {
	if u.svc.IsLocalT3(u.conn) {
		return "header" // a key the server gets and renews by itself
	}
	for _, h := range u.conn.Headers {
		if strings.EqualFold(h.Name, "Authorization") {
			return "header"
		}
	}
	if u.conn.Transport != "stdio" && u.svc.hooks.Tokens != nil {
		if st, _ := u.svc.hooks.Tokens.LoadOAuth(context.Background(), u.id); st != nil {
			return "oauth"
		}
	}
	if u.lastHTTP != nil {
		if code, _ := u.lastHTTP.get(); code == http.StatusUnauthorized {
			return "oauth"
		}
	}
	return "none"
}

func (u *upstream) setStatusLocked(st Status) {
	st.Updated = time.Now().UTC()
	if st.Tools == nil {
		st.Tools = toolInfos(u.tools)
	}
	u.status = st
	if f := u.svc.hooks.OnStatus; f != nil {
		go f(u.id, st)
	}
}

func (u *upstream) refreshToolsLocked(ctx context.Context) error {
	var list []*mcp.Tool
	for t, err := range u.session.Tools(ctx, nil) {
		if err != nil {
			return err
		}
		list = append(list, t)
	}
	u.tools = list
	u.saveTools(list)
	u.setStatusLocked(Status{State: "ok", Auth: u.authKind(), Tools: toolInfos(list)})
	return nil
}

func (u *upstream) refreshTools(ctx context.Context) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.session == nil {
		return
	}
	if err := u.refreshToolsLocked(ctx); err != nil {
		u.svc.logf("connection %s: tool list refresh failed: %v", u.id, err)
	}
}

func toolInfos(list []*mcp.Tool) []ToolInfo {
	out := make([]ToolInfo, 0, len(list))
	for _, t := range list {
		ti := ToolInfo{Name: t.Name, Description: t.Description}
		if a := t.Annotations; a != nil {
			ro := a.ReadOnlyHint
			ti.ReadOnly = &ro
			ti.Destructive = a.DestructiveHint
		}
		out = append(out, ti)
	}
	return out
}

func (u *upstream) connectLocked(ctx context.Context) (*mcp.ClientSession, error) {
	c := u.conn
	u.secrets = map[string]string{}
	client := mcp.NewClient(&mcp.Implementation{Name: "acorn-gateway", Version: u.svc.opts.Version}, &mcp.ClientOptions{
		ToolListChangedHandler: func(ctx context.Context, _ *mcp.ToolListChangedRequest) {
			go u.refreshTools(context.Background())
		},
		Capabilities: &mcp.ClientCapabilities{},
	})
	cctx, cancel := context.WithTimeout(ctx, u.svc.opts.ConnectTimeout)
	defer cancel()
	switch c.Transport {
	case "stdio":
		return u.connectStdio(cctx, client)
	case "http", "sse", "":
		return u.connectHTTP(cctx, client)
	default:
		return nil, &HumanError{State: "error", Message: fmt.Sprintf("Unknown transport %q.", c.Transport), Hint: `Use "http" or "stdio".`}
	}
}

// resolveValue turns a header/env setting into its value.
func (u *upstream) resolveValue(ctx context.Context, nv NameValue) (string, error) {
	resolve := func(ctx context.Context, name string) (string, error) {
		if u.svc.hooks.ResolveSecret == nil {
			return "", errors.New("no secret resolver")
		}
		v, err := u.svc.hooks.ResolveSecret(ctx, "", name)
		if err == nil {
			u.secrets[name] = v
		}
		return v, err
	}
	if nv.SecretRef != "" {
		return resolve(ctx, nv.SecretRef)
	}
	return vault.Expand(ctx, nv.Value, resolve, map[string]string{})
}

func (u *upstream) connectStdio(ctx context.Context, client *mcp.Client) (*mcp.ClientSession, error) {
	c := u.conn
	if c.Command == "" {
		return nil, &HumanError{State: "error", Message: "This connection has no command.", Hint: "Set the command to start, for example npx."}
	}
	path, err := exec.LookPath(c.Command)
	if err != nil {
		return nil, &HumanError{State: "error",
			Message: fmt.Sprintf("The command %q was not found on the server.", c.Command),
			Hint:    installHint(c.Command)}
	}
	env := append([]string{}, u.svc.opts.StdioEnv...)
	for _, nv := range c.Env {
		v, err := u.resolveValue(ctx, nv)
		if err != nil {
			return nil, &HumanError{State: "error", Message: fmt.Sprintf("The value of %s could not be filled in: %v.", nv.Name, err), Hint: "Check that the secret exists on the Secrets page."}
		}
		env = append(env, nv.Name+"="+v)
	}
	// The process lives as long as the connection, not as long as ctx.
	cmd := exec.Command(path, c.Args...)
	cmd.Env = env
	cmd.Dir = c.Dir
	if cmd.Dir == "" {
		cmd.Dir = u.svc.opts.StdioDir
	}
	if cmd.Dir != "" {
		os.MkdirAll(cmd.Dir, 0o755)
	}
	u.stderr = &tailBuffer{max: 4096}
	cmd.Stderr = u.stderr
	u.cmd = cmd
	// Own process group, so a stop also ends children (npx → node → chrome).
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	t := &mcp.CommandTransport{Command: cmd, TerminateDuration: 3 * time.Second}
	cs, err := client.Connect(ctx, t, nil)
	if err != nil {
		if cmd.Process != nil {
			syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
		return nil, err
	}
	go func() {
		// When the session ends, make sure the whole process group is gone.
		cs.Wait()
		if cmd.Process != nil {
			syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
			time.Sleep(2 * time.Second)
			syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
	}()
	return cs, nil
}

func (u *upstream) httpClient(ctx context.Context) (*http.Client, error) {
	hdr := http.Header{}
	for _, nv := range u.conn.Headers {
		v, err := u.resolveValue(ctx, nv)
		if err != nil {
			return nil, &HumanError{State: "error", Message: fmt.Sprintf("The header %s could not be filled in: %v.", nv.Name, err), Hint: "Check that the secret exists on the Secrets page."}
		}
		hdr.Set(nv.Name, v)
	}
	obs := &httpObservation{}
	u.lastHTTP = obs
	rt := &headerTransport{base: u.svc.baseTransport(), header: hdr, obs: obs}
	if hdr.Get("Authorization") == "" && u.svc.hooks.Tokens != nil {
		if u.svc.IsLocalT3(u.conn) {
			if err := u.svc.ensureT3Key(ctx, u.conn); err != nil {
				return nil, err
			}
		}
		ts, err := u.svc.tokenSource(ctx, u.conn)
		if err != nil {
			return nil, err
		}
		rt.tokens = ts
	}
	return &http.Client{Transport: rt}, nil
}

func (u *upstream) connectHTTP(ctx context.Context, client *mcp.Client) (*mcp.ClientSession, error) {
	if u.conn.URL == "" {
		return nil, &HumanError{State: "error", Message: "This connection has no URL.", Hint: "Enter the MCP server URL, for example https://example.com/mcp."}
	}
	hc, err := u.httpClient(ctx)
	if err != nil {
		return nil, err
	}
	if u.conn.Transport == "sse" {
		return client.Connect(ctx, &mcp.SSEClientTransport{Endpoint: u.conn.URL, HTTPClient: hc}, nil)
	}
	cs, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: u.conn.URL, HTTPClient: hc, MaxRetries: 2}, nil)
	if err == nil {
		return cs, nil
	}
	// Old servers only speak HTTP+SSE: POST to the URL fails with 4xx
	// (not 401/403). Try SSE once.
	if code, _ := u.lastHTTP.get(); code == http.StatusNotFound || code == http.StatusMethodNotAllowed || code == http.StatusBadRequest {
		if cs2, err2 := client.Connect(ctx, &mcp.SSEClientTransport{Endpoint: u.conn.URL, HTTPClient: hc}, nil); err2 == nil {
			return cs2, nil
		}
	}
	return nil, err
}

// headerTransport adds headers and the OAuth bearer token, and records the
// last status code (to detect 401 and old SSE servers).
type headerTransport struct {
	base   http.RoundTripper
	header http.Header
	tokens *storeTokenSource
	obs    *httpObservation
}

func (t *headerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	for k, vs := range t.header {
		req.Header[k] = vs
	}
	if t.tokens != nil {
		tok, err := t.tokens.Token()
		if err == nil && tok != nil && tok.AccessToken != "" {
			req.Header.Set("Authorization", "Bearer "+tok.AccessToken)
		}
	}
	resp, err := t.base.RoundTrip(req)
	if err == nil && req.Method == http.MethodPost {
		t.obs.set(resp)
	}
	if err == nil && resp.StatusCode == http.StatusUnauthorized && t.tokens != nil {
		t.tokens.invalid()
	}
	return resp, err
}

// tailBuffer keeps the last max bytes written (stderr of a process).
type tailBuffer struct {
	mu  sync.Mutex
	max int
	b   []byte
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.b = append(t.b, p...)
	if len(t.b) > t.max {
		t.b = append([]byte{}, t.b[len(t.b)-t.max:]...)
	}
	return len(p), nil
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.b)
}

func (u *upstream) stderrTail() string {
	if u.stderr == nil {
		return ""
	}
	s := strings.TrimSpace(u.stderr.String())
	lines := strings.Split(s, "\n")
	if len(lines) > 3 {
		lines = lines[len(lines)-3:]
	}
	s = strings.Join(lines, " / ")
	// Never show connection credentials in a status message.
	return vault.NewScrubber(u.secrets).String(s)
}
