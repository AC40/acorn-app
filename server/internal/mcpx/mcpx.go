package mcpx

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"acorn/internal/domain"
	"acorn/internal/tools"
)

type Authenticator func(ctx context.Context, botID, token string) error

type Backend interface {
	ListTools(ctx context.Context, key Key) ([]*mcp.Tool, error)
	CallTool(ctx context.Context, sub string, call ToolCall) (*mcp.CallToolResult, error)
}

type Key struct {
	BotID string
	Sub   string
}

type ToolCall struct {
	Name    string
	Args    json.RawMessage
	Session domain.Session
}

type Options struct {
	ServerName     string
	Version        string
	ServerNameFunc func(ctx context.Context, key Key) string
	Logger         *slog.Logger
}

const (
	sessionTimeout = time.Hour
	progressEvery  = 20 * time.Second
)

type Handler struct {
	backend  Backend
	auth     Authenticator
	opts     Options
	progress time.Duration

	mu        sync.Mutex
	endpoints map[Key]*mcp.StreamableHTTPHandler
}

func NewBackendHandler(b Backend, auth Authenticator, opts Options) *Handler {
	if opts.ServerName == "" {
		opts.ServerName = "acorn"
	}
	return &Handler{backend: b, auth: auth, opts: opts, progress: progressEvery, endpoints: map[Key]*mcp.StreamableHTTPHandler{}}
}

func NewHandler(p tools.Provider, auth Authenticator, opts Options) *Handler {
	return NewBackendHandler(&ProviderBackend{Provider: p}, auth, opts)
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	token, ok := BearerToken(r)
	if !ok {
		unauthorized(w, "missing bearer token")
		return
	}
	key := Key{BotID: r.PathValue("botId"), Sub: r.PathValue("connId")}
	if err := h.auth(r.Context(), key.BotID, token); err != nil {
		unauthorized(w, "invalid token for this bot")
		return
	}
	h.endpoint(key).ServeHTTP(w, r)
}

func unauthorized(w http.ResponseWriter, msg string) {
	w.Header().Set("WWW-Authenticate", `Bearer realm="acorn"`)
	http.Error(w, msg, http.StatusUnauthorized)
}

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
		SessionTimeout:             sessionTimeout,
		Logger:                     h.opts.Logger,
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
	srv := mcp.NewServer(&mcp.Implementation{Name: name, Version: h.opts.Version}, &mcp.ServerOptions{
		Logger:       h.opts.Logger,
		Capabilities: &mcp.ServerCapabilities{Tools: &mcp.ToolCapabilities{ListChanged: false}},
	})
	srv.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			switch method {
			case "tools/list":
				ctx = tools.WithCall(ctx, tools.Call{Session: sessionOf(key.BotID, req.GetExtra())})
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
				call := ToolCall{Name: r.Params.Name, Args: r.Params.Arguments, Session: sessionOf(key.BotID, r.Extra)}
				stop := h.keepAlive(ctx, r)
				res, err := h.backend.CallTool(ctx, key.Sub, call)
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
		t := time.NewTicker(h.progress)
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

type ProviderBackend struct {
	Provider tools.Provider
}

func (p *ProviderBackend) ListTools(ctx context.Context, key Key) ([]*mcp.Tool, error) {
	ts, err := p.Provider.ToolsFor(ctx, key.BotID)
	if err != nil {
		return nil, err
	}
	out := make([]*mcp.Tool, 0, len(ts))
	for _, t := range tools.Listed(ts) {
		out = append(out, ToMCPTool(t))
	}
	return out, nil
}

func (p *ProviderBackend) CallTool(ctx context.Context, _ string, call ToolCall) (*mcp.CallToolResult, error) {
	args := call.Args
	if len(args) == 0 || string(args) == "null" {
		args = json.RawMessage("{}")
	}
	c := tools.Call{Session: call.Session, Args: args}
	ctx = tools.WithCall(ctx, c)
	ts, err := p.Provider.ToolsFor(ctx, call.Session.BotID)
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
		res, err := safeCall(ctx, t, c)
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

const (
	MetaAtOnce          = "acorn/atOnce"
	MetaAntigravityLoad = "antigravity/alwaysLoad"
)

func ToMCPTool(t tools.Tool) *mcp.Tool {
	schema := t.InputSchema
	if len(schema) == 0 {
		schema = json.RawMessage(`{"type":"object"}`)
	}
	destroys := t.Class.Effect.Destroys() || t.Class.Effect == ""
	mt := &mcp.Tool{Name: t.Name, Description: t.Description, InputSchema: schema, Title: t.Title,
		Annotations: &mcp.ToolAnnotations{Title: t.Title, ReadOnlyHint: t.Class.Effect == domain.Reads, DestructiveHint: &destroys}}
	mt.Meta = mcp.Meta{}
	if t.Always {
		mt.Meta["anthropic/alwaysLoad"], mt.Meta[MetaAntigravityLoad] = true, true
	}
	if t.Class.AtOnce {
		mt.Meta[MetaAtOnce] = true
	}
	return mt
}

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

func ErrorResult(msg string) *mcp.CallToolResult {
	return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: msg}}}
}

const sessionHeader = "X-Acorn-Session"

func SetSession(h http.Header, s domain.Session) { h.Set(sessionHeader, s.String()) }

func sessionOf(botID string, x *mcp.RequestExtra) domain.Session {
	if x != nil {
		if s := x.Header.Get(sessionHeader); s != "" {
			return domain.ParseSession(s)
		}
	}
	return domain.ChatSession(botID)
}
