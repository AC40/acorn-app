package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"acorn/internal/acp"
	"acorn/internal/domain"
	"acorn/internal/vault"
)

// session is one run of a connection: a process, or a session with a remote
// server.
type session struct {
	svc  *Service
	conn domain.Connection

	// Set by connect, then only read.
	client *mcp.ClientSession // nil when connect failed
	auth   string             // none | oauth | header
	// secrets are the values in the connection's own settings (headers,
	// env), so that they are taken out of results too.
	secrets map[string]string
	cmd     *exec.Cmd // the stdio process, if any
	stderr  tailBuffer

	lastPost atomic.Int32 // status of the last POST
	listing  sync.Mutex   // held while the tool list is read again

	// Under the lock of the upstream.
	ending   bool // the gateway closes it itself: not a crash
	calls    int  // tool calls that run now: it is not idle
	lastUsed time.Time
}

// connect starts the session. toolsChanged runs when the server says that
// its tools changed.
func (ses *session) connect(ctx context.Context, toolsChanged func()) (err error) {
	ses.auth, ses.secrets = "none", map[string]string{}
	client := mcp.NewClient(&mcp.Implementation{Name: "acorn-gateway", Version: ses.svc.opts.Version}, &mcp.ClientOptions{
		ToolListChangedHandler: func(context.Context, *mcp.ToolListChangedRequest) { go toolsChanged() },
		Capabilities:           &mcp.ClientCapabilities{},
	})
	if ses.conn.Transport == "stdio" {
		ses.client, err = ses.connectStdio(ctx, client)
	} else {
		ses.client, err = ses.connectHTTP(ctx, client)
	}
	return err
}

// listTools reads the tool list and keeps it for sessions that open while
// the sign-in is expired (a call then asks for the sign-in).
func (ses *session) listTools(ctx context.Context) ([]*mcp.Tool, error) {
	var list []*mcp.Tool
	for t, err := range ses.client.Tools(ctx, nil) {
		if err != nil {
			return nil, err
		}
		list = append(list, t)
	}
	if len(list) > 0 {
		if b, err := json.Marshal(list); err == nil {
			ses.svc.hooks.SaveTools(ses.conn.ID, b)
		}
	}
	return list, nil
}

// value is the value of a header or env setting.
func (ses *session) value(ctx context.Context, nv domain.NameValue) (string, error) {
	resolve := func(ctx context.Context, name string) (string, error) {
		v, err := ses.svc.hooks.ResolveSecret(ctx, "", name)
		if err == nil {
			ses.secrets[name] = v
		}
		return v, err
	}
	if nv.SecretRef != nil {
		return resolve(ctx, *nv.SecretRef)
	}
	return vault.Expand(ctx, domain.Deref(nv.Value), resolve, map[string]string{})
}

func (ses *session) connectStdio(ctx context.Context, client *mcp.Client) (*mcp.ClientSession, error) {
	command := domain.Deref(ses.conn.Command)
	path, err := exec.LookPath(command)
	if err != nil {
		return nil, &HumanError{State: "error",
			Message: fmt.Sprintf("The command %q was not found on the server.", command),
			Hint:    installHint(command)}
	}
	env := acp.BuildEnv(os.Environ())
	for _, nv := range ses.conn.Env {
		v, err := ses.value(ctx, nv)
		if err != nil {
			return nil, &HumanError{State: "error", Message: fmt.Sprintf("The value of %s could not be filled in: %v.", nv.Name, err), Hint: "Check that the secret exists on the Secrets page."}
		}
		env = append(env, nv.Name+"="+v)
	}
	// The process lives as long as the session, not as long as ctx.
	cmd := exec.Command(path, ses.conn.Args...)
	cmd.Env, cmd.Dir, cmd.Stderr = env, ses.svc.opts.StdioDir, &ses.stderr
	// Own process group, so a stop also ends children (npx → node → chrome).
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	ses.cmd = cmd
	cs, err := client.Connect(ctx, &mcp.CommandTransport{Command: cmd, TerminateDuration: 3 * time.Second}, nil)
	if cmd.Process != nil {
		ses.svc.groups.Go(func() {
			if err == nil {
				cs.Wait()
			}
			endGroup(cmd.Process.Pid)
		})
	}
	return cs, err
}

// endGroup ends what is left of a process group, first kindly.
func endGroup(pid int) {
	_ = syscall.Kill(-pid, syscall.SIGTERM)
	for range 40 {
		if errors.Is(syscall.Kill(-pid, 0), syscall.ESRCH) {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	_ = syscall.Kill(-pid, syscall.SIGKILL)
}

func (ses *session) connectHTTP(ctx context.Context, client *mcp.Client) (*mcp.ClientSession, error) {
	rt := &headerTransport{header: http.Header{}, lastPost: &ses.lastPost}
	for _, nv := range ses.conn.Headers {
		v, err := ses.value(ctx, nv)
		if err != nil {
			return nil, &HumanError{State: "error", Message: fmt.Sprintf("The header %s could not be filled in: %v.", nv.Name, err), Hint: "Check that the secret exists on the Secrets page."}
		}
		rt.header.Set(nv.Name, v)
	}
	local := ses.svc.IsLocalT3(ses.conn)
	if local {
		ses.auth = "header" // a key the server gets and renews by itself
		if err := ses.svc.ensureT3Key(ctx, ses.conn); err != nil {
			return nil, err
		}
	}
	if hasAuthorization(ses.conn) {
		ses.auth = "header"
	} else {
		st, err := ses.svc.hooks.Tokens.LoadOAuth(ctx, ses.conn.ID)
		if err != nil {
			return nil, err
		}
		if st != nil && st.madeFor(domain.Deref(ses.conn.URL)) {
			if !local {
				ses.auth = "oauth"
			}
			if st.Token != nil {
				rt.tokens = &storeTokenSource{svc: ses.svc, connID: ses.conn.ID, st: st}
			}
		}
	}
	endpoint, hc := domain.Deref(ses.conn.URL), &http.Client{Transport: rt}
	cs, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: endpoint, HTTPClient: hc, MaxRetries: 2}, nil)
	if err == nil {
		return cs, nil
	}
	// Old servers only speak HTTP+SSE: POST to the URL fails with 4xx
	// (not 401/403). Try SSE once.
	switch ses.lastPost.Load() {
	case http.StatusNotFound, http.StatusMethodNotAllowed, http.StatusBadRequest:
		if cs, err := client.Connect(ctx, &mcp.SSEClientTransport{Endpoint: endpoint, HTTPClient: hc}, nil); err == nil {
			return cs, nil
		}
	}
	return nil, err
}

func hasAuthorization(c domain.Connection) bool {
	for _, h := range c.Headers {
		if strings.EqualFold(h.Name, "Authorization") {
			return true
		}
	}
	return false
}

// errUnauthorized: the server did not take the token or key. It did nothing
// with the request, so the request can be sent again.
var errUnauthorized = errors.New("the server did not accept the sign-in (401)")

// headerTransport adds headers and the OAuth token, and renews a token that
// the server refuses.
type headerTransport struct {
	header   http.Header
	tokens   *storeTokenSource // nil: no OAuth
	lastPost *atomic.Int32
}

func (t *headerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	token := ""
	if t.tokens != nil {
		var err error
		// The stream of a session (GET) goes without a token then: the server
		// refuses it, and the session goes on. An error would end it.
		if token, err = t.tokens.current(); err != nil && req.Method == http.MethodPost {
			return nil, err
		}
	}
	resp, err := t.send(req, token)
	if err != nil || resp.StatusCode != http.StatusUnauthorized || req.Method != http.MethodPost {
		return resp, err
	}
	if t.tokens != nil && req.GetBody != nil {
		resp.Body.Close()
		if token, err = t.tokens.renew(token); err != nil {
			return nil, err
		}
		again := req.Clone(req.Context())
		if again.Body, err = req.GetBody(); err != nil {
			return nil, err
		}
		if resp, err = t.send(again, token); err != nil || resp.StatusCode != http.StatusUnauthorized {
			return resp, err
		}
	}
	resp.Body.Close()
	return nil, errUnauthorized
}

func (t *headerTransport) send(req *http.Request, token string) (*http.Response, error) {
	req = req.Clone(req.Context())
	for k, vs := range t.header {
		req.Header[k] = vs
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err == nil && req.Method == http.MethodPost {
		t.lastPost.Store(int32(resp.StatusCode))
	}
	return resp, err
}

// tailBuffer keeps the last bytes written (stderr of a process).
type tailBuffer struct {
	mu sync.Mutex
	b  []byte
}

const tailMax = 4096

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.b = append(t.b, p...)
	if len(t.b) > tailMax {
		t.b = append([]byte{}, t.b[len(t.b)-tailMax:]...)
	}
	return len(p), nil
}

// stderrTail is the last lines a process wrote, without the credentials of
// the connection.
func (ses *session) stderrTail() string {
	ses.stderr.mu.Lock()
	s := strings.TrimSpace(string(ses.stderr.b))
	ses.stderr.mu.Unlock()
	lines := strings.Split(s, "\n")
	lines = lines[max(0, len(lines)-3):]
	return vault.NewScrubber(ses.secrets).String(strings.Join(lines, " / "))
}
