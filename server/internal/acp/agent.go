package acp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"acorn/internal/vault"
)

type Command struct {
	Path string
	Args []string
	Env  []string
	Dir  string
}

var (
	acornSecretEnv = []string{vault.EnvMasterKey, "ACORN_LIVEKIT_KEY", "ACORN_LIVEKIT_SECRET"}
	vendorEnv      = []string{"ANTHROPIC_BASE_URL", "ANTHROPIC_CUSTOM_HEADERS"}
)

func BuildEnv(base []string, overlays ...map[string]string) []string {
	own := slices.DeleteFunc(slices.Clone(base), func(kv string) bool {
		k, _, _ := strings.Cut(kv, "=")
		return slices.Contains(acornSecretEnv, k) || slices.Contains(vendorEnv, k)
	})
	return overlayStrippedEnv(own, overlays...)
}

func overlayStrippedEnv(base []string, overlays ...map[string]string) []string {
	over := map[string]string{}
	for _, o := range overlays {
		maps.Copy(over, o)
	}
	out := slices.DeleteFunc(slices.Clone(base), func(kv string) bool {
		k, _, _ := strings.Cut(kv, "=")
		_, ok := over[k]
		return ok
	})
	for _, k := range slices.Sorted(maps.Keys(over)) {
		out = append(out, k+"="+over[k])
	}
	return out
}

type SessionHandler interface {
	OnUpdate(kind string, raw json.RawMessage)
	RequestPermission(ctx context.Context, req RequestPermissionRequest) RequestPermissionResponse
	FS() *FSPolicy
	Terminals() *Terminals
}

type Agent struct {
	cmd    *exec.Cmd
	conn   *Conn
	stdin  io.WriteCloser
	stderr *ringBuffer
	Init   InitializeResponse

	exited  chan struct{}
	exitErr error

	mu             sync.Mutex
	sessions       map[string]SessionHandler
	pendingHandler SessionHandler
}

type StartOptions struct {
	ClientVer string
}

const initTimeout = 90 * time.Second

var trace = sync.OnceValue(func() func(dir string, line []byte) {
	p := os.Getenv("ACORN_ACP_TRACE")
	if p == "" {
		return nil
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		slog.Warn("acp: no trace of the agents", "err", err)
		return nil
	}
	return func(dir string, line []byte) {
		_, _ = fmt.Fprintf(f, "%s %s %s\n", time.Now().Format("15:04:05.000"), dir, line)
	}
})

func Start(ctx context.Context, c Command, opt StartOptions) (*Agent, error) {
	cmd := exec.Command(c.Path, c.Args...)
	cmd.Env = c.Env
	cmd.Dir = c.Dir
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	a := &Agent{
		cmd:      cmd,
		stdin:    stdin,
		stderr:   newRing(64 << 10),
		exited:   make(chan struct{}),
		sessions: map[string]SessionHandler{},
	}
	cmd.Stderr = a.stderr
	// A program that the agent left behind can hold its output open.
	cmd.WaitDelay = 5 * time.Second
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("could not start agent %s: %w", c.Path, err)
	}
	go func() {
		a.exitErr = cmd.Wait()
		close(a.exited)
	}()
	a.conn = NewConn(stdout, stdin, a, trace())

	ictx, cancel := context.WithTimeout(ctx, initTimeout)
	defer cancel()
	req := InitializeRequest{
		ProtocolVersion: ProtocolVersion,
		ClientCapabilities: ClientCapabilities{
			FS:        FileSystemCapabilities{ReadTextFile: true, WriteTextFile: true},
			Terminal:  true,
			Auth:      AuthCapabilities{Terminal: true},
			Session:   &ClientSessionCapabilities{Compaction: &struct{}{}},
			Subagents: &struct{}{},
			// Legacy flag some agents read to advertise terminal sign-in.
			Meta: Meta{"terminal-auth": true},
		},
		ClientInfo: &Implementation{Name: "acorn", Title: "Acorn", Version: opt.ClientVer},
	}
	if err := a.Call(ictx, "initialize", req, &a.Init); err != nil {
		a.Close()
		return nil, fmt.Errorf("initialize: %w", err)
	}
	if a.Init.ProtocolVersion != ProtocolVersion {
		a.Close()
		return nil, fmt.Errorf("agent speaks ACP version %d; Acorn supports version %d", a.Init.ProtocolVersion, ProtocolVersion)
	}
	return a, nil
}

func (a *Agent) Call(ctx context.Context, method string, params, result any) error {
	err := a.conn.Call(ctx, method, params, result)
	if err == nil {
		return nil
	}
	var re *RPCError
	if errors.As(err, &re) || errors.Is(err, context.Canceled) {
		return err
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("agent did not answer %s in time%s", method, a.stderrHint())
	}
	if a.conn.Err() != nil {
		return a.deathError()
	}
	return err
}

func (a *Agent) Notify(method string, params any) error { return a.conn.Notify(method, params) }

func (a *Agent) stderrHint() string {
	t := a.StderrTail(20)
	if t == "" {
		return ""
	}
	return "; agent output:\n" + t
}

func (a *Agent) deathError() error {
	select {
	case <-a.exited:
	case <-time.After(2 * time.Second):
	}
	status := "connection closed"
	select {
	case <-a.exited:
		if a.exitErr != nil {
			status = a.exitErr.Error()
		} else {
			status = "exit status 0"
		}
	default:
	}
	return &ProcessError{Status: status, Stderr: a.StderrTail(30)}
}

type ProcessError struct {
	Status string
	Stderr string
}

func (e *ProcessError) Error() string {
	s := "agent process ended (" + e.Status + ")"
	if e.Stderr != "" {
		s += ": " + e.Stderr
	}
	return s
}

func (a *Agent) Alive() bool { return a.conn.Err() == nil }

func (a *Agent) StderrTail(n int) string {
	s := strings.TrimSpace(StripANSI(a.stderr.String()))
	lines := strings.Split(s, "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

func (a *Agent) Register(sessionID string, h SessionHandler) {
	a.mu.Lock()
	a.sessions[sessionID] = h
	a.mu.Unlock()
}

func (a *Agent) Unregister(sessionID string) {
	a.mu.Lock()
	delete(a.sessions, sessionID)
	a.mu.Unlock()
}

func (a *Agent) SetPending(h SessionHandler) {
	a.mu.Lock()
	a.pendingHandler = h
	a.mu.Unlock()
}

func (a *Agent) handler(sessionID string) SessionHandler {
	a.mu.Lock()
	defer a.mu.Unlock()
	if h := a.sessions[sessionID]; h != nil {
		return h
	}
	return a.pendingHandler
}

func (a *Agent) HandleNotificationOnReadLoop(method string, params json.RawMessage) {
	if method != "session/update" {
		return
	}
	var n SessionNotification
	if json.Unmarshal(params, &n) != nil {
		return
	}
	var k updateKind
	_ = json.Unmarshal(n.Update, &k)
	if h := a.handler(n.SessionID); h != nil {
		h.OnUpdate(k.Kind, n.Update)
	}
}

func (a *Agent) HandleRequest(ctx context.Context, method string, params json.RawMessage) (any, error) {
	var sid struct {
		SessionID string `json:"sessionId"`
	}
	_ = json.Unmarshal(params, &sid)
	h := a.handler(sid.SessionID)
	if h == nil {
		return nil, &RPCError{Code: CodeNotFound, Message: "unknown session " + sid.SessionID}
	}
	decode := func(v any) error {
		if err := json.Unmarshal(params, v); err != nil {
			return &RPCError{Code: CodeInvalidParams, Message: err.Error()}
		}
		return nil
	}
	switch method {
	case "session/request_permission":
		var req RequestPermissionRequest
		if err := decode(&req); err != nil {
			return nil, err
		}
		return h.RequestPermission(ctx, req), nil
	case "fs/read_text_file":
		var req ReadTextFileRequest
		if err := decode(&req); err != nil {
			return nil, err
		}
		s, err := h.FS().ReadTextFile(req.Path, req.Line, req.Limit)
		if err != nil {
			return nil, err
		}
		return ReadTextFileResponse{Content: s}, nil
	case "fs/write_text_file":
		var req WriteTextFileRequest
		if err := decode(&req); err != nil {
			return nil, err
		}
		if err := h.FS().WriteTextFile(req.Path, req.Content); err != nil {
			return nil, err
		}
		return map[string]any{}, nil
	case "terminal/create":
		var req CreateTerminalRequest
		if err := decode(&req); err != nil {
			return nil, err
		}
		id, err := h.Terminals().Create(req)
		if err != nil {
			return nil, err
		}
		return CreateTerminalResponse{TerminalID: id}, nil
	case "terminal/output":
		var req TerminalRequest
		if err := decode(&req); err != nil {
			return nil, err
		}
		return h.Terminals().Output(req.TerminalID)
	case "terminal/wait_for_exit":
		var req TerminalRequest
		if err := decode(&req); err != nil {
			return nil, err
		}
		return h.Terminals().Wait(ctx, req.TerminalID)
	case "terminal/kill":
		var req TerminalRequest
		if err := decode(&req); err != nil {
			return nil, err
		}
		return map[string]any{}, h.Terminals().Kill(req.TerminalID)
	case "terminal/release":
		var req TerminalRequest
		if err := decode(&req); err != nil {
			return nil, err
		}
		return map[string]any{}, h.Terminals().Release(req.TerminalID)
	}
	return nil, &RPCError{Code: CodeMethodNotFound, Message: "method not found: " + method}
}

func (a *Agent) Close() error {
	_ = a.stdin.Close()
	a.conn.Close()
	if a.cmd.Process == nil {
		return nil
	}
	pgid := a.cmd.Process.Pid
	select {
	case <-a.exited:
		return nil
	case <-time.After(500 * time.Millisecond):
	}
	_ = syscall.Kill(-pgid, syscall.SIGTERM)
	select {
	case <-a.exited:
	case <-time.After(3 * time.Second):
		_ = syscall.Kill(-pgid, syscall.SIGKILL)
		_ = a.cmd.Process.Signal(os.Kill)
		<-a.exited
	}
	return nil
}

type ringBuffer struct {
	mu  sync.Mutex
	max int
	b   []byte
}

func newRing(max int) *ringBuffer { return &ringBuffer{max: max} }

func (r *ringBuffer) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.b = append(r.b, p...)
	if len(r.b) > r.max {
		r.b = append([]byte(nil), r.b[len(r.b)-r.max:]...)
	}
	return len(p), nil
}

func (r *ringBuffer) String() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return string(r.b)
}
