// Package mcpx serves tools as MCP servers over Streamable HTTP, and bridges
// stdio MCP clients to such an endpoint.
//
// Mount the handler for the Acorn tools at /mcp/bots/{botId}:
//
//	mux.Handle("/mcp/bots/{botId}", mcpx.NewHandler(provider, auth, mcpx.Options{}))
//
// Every HTTP request must carry "Authorization: Bearer <bot token>". The
// Authenticator decides whether the token belongs to the bot in the path.
// Each bot gets its own MCP session space, so one bot can never reach the
// session of another bot.
package mcpx

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"acorn/internal/tools"
)

// Authenticator checks that token is a valid bearer token for botID.
// Return a non-nil error to reject the request (HTTP 401).
type Authenticator func(ctx context.Context, botID, token string) error

// Backend is what an MCP endpoint serves: a tool list and tool calls. The
// Acorn tools (tools.Provider) and the gateway connections are backends.
type Backend interface {
	ListTools(ctx context.Context, key Key) ([]*mcp.Tool, error)
	CallTool(ctx context.Context, key Key, call ToolCall) (*mcp.CallToolResult, error)
}

// Key says which endpoint a request is for.
type Key struct {
	BotID string
	// Sub is a second path value, for example the connection id of a
	// gateway endpoint. Empty for the Acorn tools.
	Sub string
}

// ToolCall is one tools/call request.
type ToolCall struct {
	Name string
	Args json.RawMessage
	// TurnID comes from the X-Acorn-Turn-Id request header when the runtime
	// sets it. Often empty.
	TurnID string
	// Header holds the HTTP headers of the request, when known.
	Header http.Header
}

// Options configure a handler.
type Options struct {
	// ServerName is the MCP server name reported to clients. Default "acorn".
	ServerName string
	// Version is reported to clients. Default "dev".
	Version string
	// Instructions are sent to clients at initialize.
	Instructions string
	// KeyFunc reads the endpoint key from a request. Default: path values
	// "botId" and "connId" (Go 1.22 patterns), else parsed from a path
	// /mcp/bots/<botId>[/conn/<connId>].
	KeyFunc func(r *http.Request) (Key, bool)
	// InstructionsFunc returns per-endpoint instructions (overrides
	// Instructions when it returns a non-empty string).
	InstructionsFunc func(ctx context.Context, key Key) string
	// ServerNameFunc returns a per-endpoint server name.
	ServerNameFunc func(ctx context.Context, key Key) string
	// SessionTimeout closes idle sessions. Default 1 hour.
	SessionTimeout time.Duration
	// ProgressInterval is how often a running tool call tells the client
	// that it is still running. Default 20 seconds.
	ProgressInterval time.Duration
	Logger           *slog.Logger
}

// DefaultKey reads the key from path values or the URL path.
func DefaultKey(r *http.Request) (Key, bool) {
	k := Key{BotID: r.PathValue("botId"), Sub: r.PathValue("connId")}
	if k.BotID != "" {
		return k, true
	}
	p := r.URL.Path
	i := strings.Index(p, "/mcp/bots/")
	if i < 0 {
		return Key{}, false
	}
	parts := strings.Split(strings.Trim(p[i+len("/mcp/bots/"):], "/"), "/")
	if len(parts) == 0 || parts[0] == "" {
		return Key{}, false
	}
	k.BotID = parts[0]
	if len(parts) >= 3 && parts[1] == "conn" {
		k.Sub = parts[2]
	}
	return k, true
}

// Handler serves one Backend for many endpoints (one per Key).
type Handler struct {
	backend Backend
	auth    Authenticator
	opts    Options

	mu        sync.Mutex
	endpoints map[Key]*mcp.StreamableHTTPHandler
}

// NewBackendHandler returns an http.Handler that serves b.
func NewBackendHandler(b Backend, auth Authenticator, opts Options) *Handler {
	if opts.ServerName == "" {
		opts.ServerName = "acorn"
	}
	if opts.Version == "" {
		opts.Version = "dev"
	}
	if opts.KeyFunc == nil {
		opts.KeyFunc = DefaultKey
	}
	if opts.SessionTimeout == 0 {
		opts.SessionTimeout = time.Hour
	}
	if opts.ProgressInterval == 0 {
		opts.ProgressInterval = 20 * time.Second
	}
	return &Handler{backend: b, auth: auth, opts: opts, endpoints: map[Key]*mcp.StreamableHTTPHandler{}}
}

// NewHandler serves the tools of a tools.Provider, one MCP server per bot.
func NewHandler(p tools.Provider, auth Authenticator, opts Options) *Handler {
	return NewBackendHandler(&ProviderBackend{Provider: p}, auth, opts)
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	key, ok := h.opts.KeyFunc(r)
	if !ok || key.BotID == "" {
		http.Error(w, "unknown MCP endpoint", http.StatusNotFound)
		return
	}
	token, ok := BearerToken(r)
	if !ok {
		unauthorized(w, "missing bearer token")
		return
	}
	if h.auth == nil {
		unauthorized(w, "no authenticator configured")
		return
	}
	if err := h.auth(r.Context(), key.BotID, token); err != nil {
		unauthorized(w, "invalid token for this bot")
		return
	}
	h.endpoint(key).ServeHTTP(w, r)
}

// Forget drops the sessions of an endpoint (for example when a bot is
// deleted or a connection is removed). Clients reconnect on their next call.
func (h *Handler) Forget(key Key) {
	h.mu.Lock()
	delete(h.endpoints, key)
	h.mu.Unlock()
}

func unauthorized(w http.ResponseWriter, msg string) {
	w.Header().Set("WWW-Authenticate", `Bearer realm="acorn"`)
	http.Error(w, msg, http.StatusUnauthorized)
}

// BearerToken reads "Authorization: Bearer <token>".
func BearerToken(r *http.Request) (string, bool) {
	v := r.Header.Get("Authorization")
	if len(v) > 7 && strings.EqualFold(v[:7], "bearer ") {
		t := strings.TrimSpace(v[7:])
		return t, t != ""
	}
	return "", false
}

func (h *Handler) endpoint(key Key) *mcp.StreamableHTTPHandler {
	h.mu.Lock()
	defer h.mu.Unlock()
	if e, ok := h.endpoints[key]; ok {
		return e
	}
	srv := h.newServer(key)
	e := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv }, &mcp.StreamableHTTPOptions{
		SessionTimeout: h.opts.SessionTimeout,
		Logger:         h.opts.Logger,
		// Agents on other machines reach the server by host name.
		DisableLocalhostProtection: true,
	})
	h.endpoints[key] = e
	return e
}

func (h *Handler) newServer(key Key) *mcp.Server {
	ctx := context.Background()
	name := h.opts.ServerName
	if h.opts.ServerNameFunc != nil {
		if n := h.opts.ServerNameFunc(ctx, key); n != "" {
			name = n
		}
	}
	instr := h.opts.Instructions
	if h.opts.InstructionsFunc != nil {
		if s := h.opts.InstructionsFunc(ctx, key); s != "" {
			instr = s
		}
	}
	srv := mcp.NewServer(&mcp.Implementation{Name: name, Version: h.opts.Version}, &mcp.ServerOptions{
		Instructions: instr,
		Logger:       h.opts.Logger,
		// Tools are served by the middleware below, so the tool list is
		// always fresh (it depends on bot permissions and connection state).
		Capabilities: &mcp.ServerCapabilities{Tools: &mcp.ToolCapabilities{ListChanged: false}},
	})
	srv.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			switch method {
			case "tools/list":
				if x := req.GetExtra(); x != nil && x.Header != nil {
					// The list can depend on the session, too.
					ctx = tools.WithSide(tools.WithRoutine(ctx, x.Header.Get(tools.RoutineHeader)), x.Header.Get(tools.SideHeader))
				}
				list, err := h.backend.ListTools(ctx, key)
				if err != nil {
					return nil, err
				}
				if list == nil {
					list = []*mcp.Tool{}
				}
				return &mcp.ListToolsResult{Tools: list}, nil
			case "tools/call":
				r, ok := req.(*mcp.CallToolRequest)
				if !ok {
					return next(ctx, method, req)
				}
				call := ToolCall{Name: r.Params.Name, Args: r.Params.Arguments}
				if r.Extra != nil && r.Extra.Header != nil {
					call.Header = r.Extra.Header
					call.TurnID = r.Extra.Header.Get("X-Acorn-Turn-Id")
				}
				stop := h.keepAlive(ctx, r)
				res, err := h.backend.CallTool(ctx, key, call)
				stop()
				if err != nil {
					return nil, err
				}
				if res.Content == nil {
					res.Content = []mcp.Content{}
				}
				return res, nil
			}
			return next(ctx, method, req)
		}
	})
	return srv
}

// keepAlive sends a progress notification at every interval while a tool
// call runs, and returns the function that stops it.
//
// A tool call can wait a long time: for a person to approve it, for another
// bot to answer, for a Mac to act. Agents give up on a tool that sends
// "no response or progress" for some minutes (Claude: 300 seconds); the
// call then fails, and an approval the user gives later comes too late.
// Progress resets that timer. It needs the progress token of the request;
// a client that sends none gets no notifications.
func (h *Handler) keepAlive(ctx context.Context, r *mcp.CallToolRequest) (stop func()) {
	if r == nil || r.Params == nil || r.Session == nil {
		return func() {}
	}
	token := r.Params.GetProgressToken()
	if token == nil {
		return func() {}
	}
	done := make(chan struct{})
	go func() {
		t := time.NewTicker(h.opts.ProgressInterval)
		defer t.Stop()
		n := 0.0
		for {
			select {
			case <-done:
				return
			case <-ctx.Done():
				return
			case <-t.C:
				n++
				_ = r.Session.NotifyProgress(ctx, &mcp.ProgressNotificationParams{ProgressToken: token, Progress: n, Message: "Still running."})
			}
		}
	}()
	var once sync.Once
	return func() { once.Do(func() { close(done) }) }
}

// ProviderBackend adapts a tools.Provider to a Backend. Sub is ignored.
type ProviderBackend struct {
	Provider tools.Provider
}

func (p *ProviderBackend) ListTools(ctx context.Context, key Key) ([]*mcp.Tool, error) {
	ts, err := p.Provider.ToolsFor(ctx, key.BotID)
	if err != nil {
		return nil, err
	}
	out := make([]*mcp.Tool, 0, len(ts))
	for _, t := range ts {
		out = append(out, ToMCPTool(t))
	}
	return out, nil
}

func (p *ProviderBackend) CallTool(ctx context.Context, key Key, call ToolCall) (*mcp.CallToolResult, error) {
	routineID := call.Header.Get(tools.RoutineHeader)
	ts, err := p.Provider.ToolsFor(tools.WithSide(tools.WithRoutine(ctx, routineID), call.Header.Get(tools.SideHeader)), key.BotID)
	if err != nil {
		return nil, err
	}
	for _, t := range ts {
		if t.Name != call.Name {
			continue
		}
		if t.Handler == nil {
			return ErrorResult(fmt.Sprintf("Tool %s has no handler.", t.Name)), nil
		}
		args := call.Args
		if len(args) == 0 || string(args) == "null" {
			args = json.RawMessage("{}")
		}
		c := tools.Call{BotID: key.BotID, TurnID: call.TurnID,
			GroupID: call.Header.Get("X-Acorn-Group"), TaskID: call.Header.Get("X-Acorn-Task"), RoutineID: routineID, SideID: call.Header.Get(tools.SideHeader), Args: args}
		res, err := safeCall(tools.WithCall(tools.WithSide(tools.WithRoutine(ctx, routineID), c.SideID), c), t, c)
		if err != nil {
			return ErrorResult(err.Error()), nil
		}
		return ToMCPResult(res), nil
	}
	return ErrorResult(fmt.Sprintf("Unknown tool %q. Call tools/list to see the tools you can use.", call.Name)), nil
}

func safeCall(ctx context.Context, t tools.Tool, c tools.Call) (res tools.Result, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("tool %s failed with an internal error: %v", t.Name, r)
		}
	}()
	return t.Handler(ctx, c)
}

// ToMCPTool converts a tools.Tool to an MCP tool definition.
func ToMCPTool(t tools.Tool) *mcp.Tool {
	schema := t.InputSchema
	if len(schema) == 0 {
		schema = json.RawMessage(`{"type":"object"}`)
	}
	mt := &mcp.Tool{Name: t.Name, Description: t.Description, InputSchema: schema, Title: t.Annotations.Title}
	if t.Always {
		mt.Meta = mcp.Meta{"anthropic/alwaysLoad": true}
	}
	a := t.Annotations
	if a.Title != "" || a.ReadOnlyHint != nil || a.DestructiveHint != nil || a.IdempotentHint != nil || a.OpenWorldHint != nil {
		mt.Annotations = &mcp.ToolAnnotations{
			Title:           a.Title,
			DestructiveHint: a.DestructiveHint,
			OpenWorldHint:   a.OpenWorldHint,
		}
		if a.ReadOnlyHint != nil {
			mt.Annotations.ReadOnlyHint = *a.ReadOnlyHint
		}
		if a.IdempotentHint != nil {
			mt.Annotations.IdempotentHint = *a.IdempotentHint
		}
	}
	return mt
}

// AnnotationsFromMCP converts MCP tool annotations back to tools.Annotations.
func AnnotationsFromMCP(a *mcp.ToolAnnotations) tools.Annotations {
	if a == nil {
		return tools.Annotations{}
	}
	ro, idem := a.ReadOnlyHint, a.IdempotentHint
	return tools.Annotations{
		Title:           a.Title,
		ReadOnlyHint:    &ro,
		DestructiveHint: a.DestructiveHint,
		IdempotentHint:  &idem,
		OpenWorldHint:   a.OpenWorldHint,
	}
}

// ToMCPResult maps a tools.Result to MCP content. "text" → text content,
// "image" → image content, "audio" → audio content. Base64 data that does
// not decode is sent as text, so nothing is lost silently.
func ToMCPResult(r tools.Result) *mcp.CallToolResult {
	out := &mcp.CallToolResult{IsError: r.IsError, Content: []mcp.Content{}}
	for _, c := range r.Content {
		switch c.Type {
		case "image", "audio":
			data, err := base64.StdEncoding.DecodeString(c.Data)
			if err != nil {
				out.Content = append(out.Content, &mcp.TextContent{Text: fmt.Sprintf("[%s could not be decoded: %v]", c.Type, err)})
				continue
			}
			if c.Type == "image" {
				out.Content = append(out.Content, &mcp.ImageContent{Data: data, MIMEType: c.MimeType})
			} else {
				out.Content = append(out.Content, &mcp.AudioContent{Data: data, MIMEType: c.MimeType})
			}
		default:
			out.Content = append(out.Content, &mcp.TextContent{Text: c.Text})
		}
	}
	return out
}

// FromMCPResult maps MCP content back to a tools.Result (for clients of the
// gateway inside the server, such as the native loop).
func FromMCPResult(r *mcp.CallToolResult) tools.Result {
	out := tools.Result{IsError: r.IsError}
	for _, c := range r.Content {
		switch v := c.(type) {
		case *mcp.TextContent:
			out.Content = append(out.Content, tools.Content{Type: "text", Text: v.Text})
		case *mcp.ImageContent:
			out.Content = append(out.Content, tools.Content{Type: "image", MimeType: v.MIMEType, Data: base64.StdEncoding.EncodeToString(v.Data)})
		case *mcp.AudioContent:
			out.Content = append(out.Content, tools.Content{Type: "audio", MimeType: v.MIMEType, Data: base64.StdEncoding.EncodeToString(v.Data)})
		case *mcp.EmbeddedResource:
			if v.Resource != nil && v.Resource.Text != "" {
				out.Content = append(out.Content, tools.Content{Type: "text", Text: v.Resource.Text})
			}
		case *mcp.ResourceLink:
			out.Content = append(out.Content, tools.Content{Type: "text", Text: v.URI})
		default:
			if b, err := json.Marshal(c); err == nil {
				out.Content = append(out.Content, tools.Content{Type: "text", Text: string(b)})
			}
		}
	}
	if len(out.Content) == 0 && r.StructuredContent != nil {
		if b, err := json.Marshal(r.StructuredContent); err == nil {
			out.Content = append(out.Content, tools.Content{Type: "text", Text: string(b)})
		}
	}
	return out
}

// ErrorResult is a tool error the model can read.
func ErrorResult(msg string) *mcp.CallToolResult {
	return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: msg}}}
}

// ErrNoEndpoint is returned for unknown endpoints.
var ErrNoEndpoint = errors.New("mcpx: unknown endpoint")
