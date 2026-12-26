package gateway

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"acorn/internal/domain"
)

// upstream is one connection with its settings: at most one session at a
// time, and what is known about it. mu is only held for moments, never while
// something waits for a server or a program.
type upstream struct {
	svc         *Service
	conn        domain.Connection
	fingerprint string

	mu       sync.Mutex
	session  *session // nil: not running
	starting *start   // nil: no start runs
	closed   bool     // for good: the settings changed, or it is gone
	tools    []*mcp.Tool
	status   Status
	// After a failed start the next one waits until nextTry.
	failed   *HumanError
	failures int
	nextTry  time.Time
}

// start is an attempt to start a session. All callers wait for the same one.
type start struct {
	cancel  context.CancelFunc
	done    chan struct{}
	session *session
	err     error
}

// errClosed: the upstream was closed; its connection has to be looked up again.
var errClosed = &HumanError{State: "error", Message: "The connection was changed or removed while it started.", Hint: "Try again."}

func fingerprint(c domain.Connection) string {
	c.BotIDs = nil // who may use it does not matter for the session
	b, _ := json.Marshal(c.ConnectionInput)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// ensure returns the live session and starts one if needed. A start goes on
// when ctx ends: others may wait for it.
func (u *upstream) ensure(ctx context.Context) (*session, error) {
	u.mu.Lock()
	switch {
	case u.closed:
		u.mu.Unlock()
		return nil, errClosed
	case u.session != nil:
		defer u.mu.Unlock()
		u.session.lastUsed = time.Now()
		return u.session, nil
	case u.starting == nil && time.Now().Before(u.nextTry):
		defer u.mu.Unlock()
		return nil, u.failed
	}
	st := u.starting
	if st == nil {
		sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), u.svc.opts.ConnectTimeout)
		st = &start{cancel: cancel, done: make(chan struct{})}
		u.starting = st
		go u.start(sctx, st)
	}
	u.mu.Unlock()
	select {
	case <-st.done:
		return st.session, st.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (u *upstream) start(ctx context.Context, st *start) {
	defer close(st.done)
	defer st.cancel()
	ses := &session{svc: u.svc, conn: u.conn}
	err := ses.connect(ctx, func() { <-st.done; u.refreshTools(ses) })
	var tools []*mcp.Tool
	if err == nil {
		tools, err = ses.listTools(ctx)
	}
	if errors.Is(err, errUnauthorized) && ses.auth == "none" {
		ses.auth = "oauth" // no key and no sign-in yet: it asks for one
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	u.starting = nil
	switch {
	case u.closed:
		st.err = errClosed
	case err != nil:
		he := ses.humanize(err)
		u.failures++
		u.nextTry = time.Now().Add(time.Duration(1<<min(u.failures-1, 5)) * time.Second)
		u.failed, st.err = he, he
		u.setStatus(Status{State: he.State, Auth: ses.auth, Error: he.Message, Hint: he.Hint})
	default:
		u.failures, u.nextTry = 0, time.Time{}
		ses.lastUsed = time.Now()
		u.session, st.session = ses, ses
		u.tools = tools
		u.setStatus(Status{State: "ok", Auth: ses.auth})
		go u.watch(ses)
		return
	}
	if ses.client != nil {
		go ses.client.Close()
	}
}

// watch notices when a session ends by itself (process crashed, server
// closed).
func (u *upstream) watch(ses *session) {
	err := ses.client.Wait()
	u.mu.Lock()
	defer u.mu.Unlock()
	if ses.ending {
		return
	}
	if u.session == ses {
		u.session = nil
	}
	if u.session != nil {
		return // a new session already runs
	}
	clean := err == nil || errors.Is(err, mcp.ErrConnectionClosed) || errors.Is(err, io.EOF)
	if ses.cmd != nil && ses.cmd.ProcessState != nil && !ses.cmd.ProcessState.Success() {
		clean = false // it crashed or was killed
	}
	if clean {
		// The server exited on its own while idle (many stdio servers do). It
		// starts again on the next call: not an error.
		return
	}
	u.svc.log.Warn("a connection ended", "connection", u.conn.ID, "error", err)
	msg := "The connection stopped. It starts again on the next call."
	if tail := ses.stderrTail(); tail != "" {
		msg += " Last output: " + tail
	}
	u.setStatus(Status{State: "error", Auth: ses.auth, Error: msg})
}

// end closes a session on purpose: that is not a crash.
func (u *upstream) end(ses *session) {
	u.mu.Lock()
	ses.ending = true
	u.mu.Unlock()
	u.drop(ses)
}

// drop closes a session, so that the next call starts a new one.
func (u *upstream) drop(ses *session) {
	u.mu.Lock()
	if u.session == ses {
		u.session = nil
	}
	u.mu.Unlock()
	ses.client.Close()
}

// close stops the connection for good and waits for a start that runs.
func (u *upstream) close() {
	u.mu.Lock()
	u.closed = true
	ses, st := u.session, u.starting
	u.mu.Unlock()
	if st != nil {
		st.cancel()
		<-st.done
	}
	if ses != nil {
		u.end(ses)
	}
}

// call runs a tool. The session stays open for as long as it takes.
func (u *upstream) call(ctx context.Context, ses *session, tool string, args json.RawMessage) (*mcp.CallToolResult, error) {
	u.mu.Lock()
	ses.calls++
	u.mu.Unlock()
	defer func() {
		u.mu.Lock()
		ses.calls--
		ses.lastUsed = time.Now()
		u.mu.Unlock()
	}()
	return ses.client.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: args})
}

func (u *upstream) toolList() []*mcp.Tool {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.tools
}

// refreshTools reads the tool list again after the server said that it
// changed.
func (u *upstream) refreshTools(ses *session) {
	ctx, cancel := context.WithTimeout(context.Background(), u.svc.opts.ConnectTimeout)
	defer cancel()
	ses.listing.Lock() // an older list must not come last
	defer ses.listing.Unlock()
	tools, err := ses.listTools(ctx)
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.session != ses {
		return
	}
	if err != nil {
		u.svc.log.Warn("the new tool list of a connection could not be read", "connection", u.conn.ID, "error", err)
		return
	}
	u.tools = tools
	u.setStatus(Status{State: "ok", Auth: ses.auth})
}

// setStatus keeps and reports a status with the tools that are known. The
// caller holds mu.
func (u *upstream) setStatus(st Status) {
	st.Tools = toolInfos(u.tools)
	u.status = st
	u.svc.tell(u.conn.ID, st)
}

func toolInfos(list []*mcp.Tool) []domain.ConnectionTool {
	out := make([]domain.ConnectionTool, 0, len(list))
	for _, t := range list {
		ti := domain.ConnectionTool{Name: t.Name, Description: t.Description}
		if a := t.Annotations; a != nil {
			ti.ReadOnly, ti.Destructive = &a.ReadOnlyHint, a.DestructiveHint
		}
		out = append(out, ti)
	}
	return out
}
