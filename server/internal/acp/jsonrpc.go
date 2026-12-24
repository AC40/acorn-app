// Package acp is a client for the Agent Client Protocol (ACP, v1): JSON-RPC
// 2.0 over newline-delimited stdio. It starts an agent process, speaks the
// protocol, serves the client side (fs, terminals, permissions), and adapts a
// session to the Acorn runtime contract (see Runtime).
package acp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"
)

// JSON-RPC and ACP error codes.
const (
	CodeParseError     = -32700
	CodeInvalidRequest = -32600
	CodeMethodNotFound = -32601
	CodeInvalidParams  = -32602
	CodeInternalError  = -32603
	CodeCancelled      = -32800
	CodeAuthRequired   = -32000
	CodeNotFound       = -32002
)

// RPCError is a JSON-RPC error object.
type RPCError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

func (e *RPCError) Error() string {
	msg := e.Message
	if len(e.Data) > 0 && string(e.Data) != "null" {
		var s string
		if json.Unmarshal(e.Data, &s) == nil && s != "" {
			msg += ": " + s
		} else {
			d := string(e.Data)
			if len(d) > 500 {
				d = d[:500] + "…"
			}
			msg += ": " + d
		}
	}
	return fmt.Sprintf("%s (code %d)", msg, e.Code)
}

// IsAuthRequired reports whether err is an ACP "authentication required" error.
func IsAuthRequired(err error) bool {
	var re *RPCError
	if errors.As(err, &re) {
		if re.Code == CodeAuthRequired {
			return true
		}
		m := strings.ToLower(re.Message)
		return strings.Contains(m, "auth") && (strings.Contains(m, "required") || strings.Contains(m, "login") || strings.Contains(m, "sign in"))
	}
	return false
}

// IsMethodNotFound reports whether err is a JSON-RPC "method not found" error.
func IsMethodNotFound(err error) bool {
	var re *RPCError
	return errors.As(err, &re) && re.Code == CodeMethodNotFound
}

type wireMsg struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *RPCError       `json:"error,omitempty"`
}

// Handler serves requests and notifications that the peer sends.
//
// HandleRequest runs on its own goroutine and may block. HandleNotification
// runs on the read loop in arrival order, so it must not block for long.
type Handler interface {
	HandleRequest(ctx context.Context, method string, params json.RawMessage) (any, error)
	HandleNotification(method string, params json.RawMessage)
}

// Conn is one JSON-RPC connection.
type Conn struct {
	w       io.Writer
	wmu     sync.Mutex
	handler Handler

	nextID  atomic.Int64
	mu      sync.Mutex
	pending map[string]chan wireMsg
	// inflight holds cancel funcs of incoming requests, keyed by raw id.
	inflight map[string]context.CancelFunc
	closed   bool
	closeErr error
	done     chan struct{}

	// Trace, when set, receives every line in ("<<") and out (">>").
	Trace func(dir string, line []byte)
}

// NewConn starts reading r. Call Close (or let r hit EOF) to stop.
func NewConn(r io.Reader, w io.Writer, h Handler) *Conn {
	c := &Conn{
		w:        w,
		handler:  h,
		pending:  map[string]chan wireMsg{},
		inflight: map[string]context.CancelFunc{},
		done:     make(chan struct{}),
	}
	go c.readLoop(r)
	return c
}

// Done is closed when the connection ends.
func (c *Conn) Done() <-chan struct{} { return c.done }

// Err returns why the connection ended (nil while open).
func (c *Conn) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.closeErr
}

func (c *Conn) readLoop(r io.Reader) {
	br := bufio.NewReaderSize(r, 1<<20)
	var err error
	for {
		var line []byte
		line, err = readLine(br)
		if len(line) > 0 {
			c.dispatch(line)
		}
		if err != nil {
			break
		}
	}
	if err == io.EOF {
		err = io.ErrUnexpectedEOF
	}
	c.shutdown(err)
}

// readLine reads one full line of any length.
func readLine(br *bufio.Reader) ([]byte, error) {
	var buf []byte
	for {
		chunk, isPrefix, err := br.ReadLine()
		buf = append(buf, chunk...)
		if err != nil {
			return buf, err
		}
		if !isPrefix {
			return buf, nil
		}
	}
}

func (c *Conn) shutdown(err error) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.closed = true
	c.closeErr = err
	pend := c.pending
	c.pending = map[string]chan wireMsg{}
	for _, cancel := range c.inflight {
		cancel()
	}
	c.mu.Unlock()
	for _, ch := range pend {
		close(ch)
	}
	close(c.done)
}

// Close ends the connection. Pending calls fail with ErrClosed.
func (c *Conn) Close() { c.shutdown(ErrClosed) }

// ErrClosed is returned for calls on a closed connection.
var ErrClosed = errors.New("acp: connection closed")

func (c *Conn) dispatch(line []byte) {
	line = []byte(strings.TrimSpace(string(line)))
	if len(line) == 0 || line[0] != '{' {
		return // agents sometimes print junk to stdout; ignore non-JSON lines
	}
	if c.Trace != nil {
		c.Trace("<<", line)
	}
	var m wireMsg
	if err := json.Unmarshal(line, &m); err != nil {
		return
	}
	switch {
	case m.Method != "" && len(m.ID) > 0 && string(m.ID) != "null":
		c.serveRequest(m)
	case m.Method != "":
		if m.Method == "$/cancel_request" {
			var p struct {
				RequestID json.RawMessage `json:"requestId"`
			}
			_ = json.Unmarshal(m.Params, &p)
			c.mu.Lock()
			if cancel := c.inflight[string(p.RequestID)]; cancel != nil {
				cancel()
			}
			c.mu.Unlock()
			return
		}
		if c.handler != nil {
			c.handler.HandleNotification(m.Method, m.Params)
		}
	default:
		key := string(m.ID)
		c.mu.Lock()
		ch := c.pending[key]
		delete(c.pending, key)
		c.mu.Unlock()
		if ch != nil {
			ch <- m
			close(ch)
		}
	}
}

func (c *Conn) serveRequest(m wireMsg) {
	ctx, cancel := context.WithCancel(context.Background())
	key := string(m.ID)
	c.mu.Lock()
	c.inflight[key] = cancel
	c.mu.Unlock()
	go func() {
		defer func() {
			c.mu.Lock()
			delete(c.inflight, key)
			c.mu.Unlock()
			cancel()
		}()
		var res any
		var err error
		func() {
			defer func() {
				if r := recover(); r != nil {
					err = fmt.Errorf("panic in handler: %v", r)
				}
			}()
			if c.handler == nil {
				err = &RPCError{Code: CodeMethodNotFound, Message: "method not found: " + m.Method}
				return
			}
			res, err = c.handler.HandleRequest(ctx, m.Method, m.Params)
		}()
		out := wireMsg{JSONRPC: "2.0", ID: m.ID}
		if err != nil {
			var re *RPCError
			if errors.As(err, &re) {
				out.Error = re
			} else if ctx.Err() != nil {
				out.Error = &RPCError{Code: CodeCancelled, Message: "request cancelled"}
			} else {
				out.Error = &RPCError{Code: CodeInternalError, Message: err.Error()}
			}
		} else {
			b, merr := json.Marshal(res)
			if merr != nil {
				out.Error = &RPCError{Code: CodeInternalError, Message: merr.Error()}
			} else {
				out.Result = b
			}
		}
		_ = c.write(out)
	}()
}

func (c *Conn) write(m wireMsg) error {
	m.JSONRPC = "2.0"
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	if c.Trace != nil {
		c.Trace(">>", b)
	}
	b = append(b, '\n')
	c.wmu.Lock()
	defer c.wmu.Unlock()
	_, err = c.w.Write(b)
	return err
}

// Notify sends a notification.
func (c *Conn) Notify(method string, params any) error {
	if c.Err() != nil {
		return c.Err()
	}
	b, err := json.Marshal(params)
	if err != nil {
		return err
	}
	return c.write(wireMsg{Method: method, Params: b})
}

// Call sends a request and waits for the response. When ctx ends first, it
// sends $/cancel_request and returns ctx.Err().
func (c *Conn) Call(ctx context.Context, method string, params, result any) error {
	b, err := json.Marshal(params)
	if err != nil {
		return err
	}
	id := c.nextID.Add(1)
	idRaw := json.RawMessage(fmt.Sprintf("%d", id))
	ch := make(chan wireMsg, 1)
	c.mu.Lock()
	if c.closed {
		err := c.closeErr
		c.mu.Unlock()
		return err
	}
	c.pending[string(idRaw)] = ch
	c.mu.Unlock()
	if err := c.write(wireMsg{ID: idRaw, Method: method, Params: b}); err != nil {
		c.mu.Lock()
		delete(c.pending, string(idRaw))
		c.mu.Unlock()
		return fmt.Errorf("acp: write %s: %w", method, err)
	}
	select {
	case m, ok := <-ch:
		if !ok {
			if e := c.Err(); e != nil {
				return e
			}
			return ErrClosed
		}
		if m.Error != nil {
			return m.Error
		}
		if result != nil && len(m.Result) > 0 {
			if err := json.Unmarshal(m.Result, result); err != nil {
				return fmt.Errorf("acp: decode %s result: %w", method, err)
			}
		}
		return nil
	case <-ctx.Done():
		c.mu.Lock()
		delete(c.pending, string(idRaw))
		c.mu.Unlock()
		_ = c.Notify("$/cancel_request", map[string]any{"requestId": id})
		return ctx.Err()
	}
}
