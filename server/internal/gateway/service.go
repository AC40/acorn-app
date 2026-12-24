package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"acorn/internal/mcpx"
	"acorn/internal/tools"
	"acorn/internal/vault"
)

// Options configure the Service.
type Options struct {
	// PublicURL is the server's base URL as the user's browser reaches it,
	// for the OAuth redirect: PublicURL + "/oauth/callback".
	PublicURL string
	// ClientName is shown on OAuth consent screens. Default "Acorn".
	ClientName string
	Version    string
	// StdioDir is the default working folder of stdio connections.
	StdioDir string
	// StdioEnv is the base environment of stdio processes. Default
	// os.Environ().
	StdioEnv []string
	// ConnectTimeout bounds starting a connection (npx may download
	// packages first). Default 2 minutes.
	ConnectTimeout time.Duration
	// IdleTimeout stops connections not used for this long (frees browsers
	// and processes). They start again on the next call. Default 20 minutes;
	// negative disables.
	IdleTimeout time.Duration
	// HTTPTransport is the base transport for remote servers and OAuth.
	HTTPTransport http.RoundTripper
	Logger        *slog.Logger
	// T3Home is T3 Code's data folder, for connections to T3 Code on this
	// machine (t3local.go). Default $T3CODE_HOME or ~/.t3; "-" turns the
	// automatic T3 Code sign-in off.
	T3Home string
	// T3Command is the t3 program. Default: the one of the running T3
	// Code version, else t3 on PATH.
	T3Command string
	// T3Access is what bots may do in T3 Code (one of T3Accesses).
	// Default T3DefaultAccess.
	T3Access string
}

// Service is the MCP gateway.
type Service struct {
	opts  Options
	hooks Hooks

	mu        sync.Mutex
	upstreams map[string]*upstream
	pending   map[string]*pendingAuth
	// t3Stale and t3Signed track local T3 Code keys (t3local.go).
	t3Stale  map[string]bool
	t3Signed map[string]time.Time

	handler *mcpx.Handler
	stop    chan struct{}
	once    sync.Once
}

// New returns a gateway service. Call Close to stop all connections.
func New(opts Options, hooks Hooks) *Service {
	if opts.ClientName == "" {
		opts.ClientName = "Acorn"
	}
	if opts.Version == "" {
		opts.Version = "dev"
	}
	if opts.StdioEnv == nil {
		opts.StdioEnv = os.Environ()
	}
	if opts.ConnectTimeout == 0 {
		opts.ConnectTimeout = 2 * time.Minute
	}
	if opts.IdleTimeout == 0 {
		opts.IdleTimeout = 20 * time.Minute
	}
	s := &Service{opts: opts, hooks: hooks, upstreams: map[string]*upstream{}, pending: map[string]*pendingAuth{}, stop: make(chan struct{})}
	s.handler = mcpx.NewBackendHandler(s, hooks.Authenticate, mcpx.Options{
		ServerName: "acorn-connection",
		Version:    opts.Version,
		ServerNameFunc: func(ctx context.Context, key mcpx.Key) string {
			if c, err := s.lookup(ctx, key); err == nil && c.Name != "" {
				return c.Name
			}
			return ""
		},
		Logger: opts.Logger,
	})
	if opts.IdleTimeout > 0 {
		go s.janitor()
	}
	return s
}

// Handler serves /mcp/bots/{botId}/conn/{connId}.
func (s *Service) Handler() http.Handler { return s.handler }

// EndpointPath is the path of a bot's endpoint for a connection.
func EndpointPath(botID, connID string) string {
	return "/mcp/bots/" + botID + "/conn/" + connID
}

// Close stops every connection.
func (s *Service) Close() error {
	s.once.Do(func() { close(s.stop) })
	s.mu.Lock()
	ups := s.upstreams
	s.upstreams = map[string]*upstream{}
	s.mu.Unlock()
	for _, u := range ups {
		u.close()
	}
	return nil
}

// Invalidate stops a connection (after an edit or delete). The next use
// starts it with the current settings.
func (s *Service) Invalidate(connID string) {
	s.mu.Lock()
	u := s.upstreams[connID]
	delete(s.upstreams, connID)
	s.mu.Unlock()
	if u != nil {
		u.close()
	}
}

// Status returns the last known status of a connection.
func (s *Service) Status(connID string) Status {
	s.mu.Lock()
	u := s.upstreams[connID]
	s.mu.Unlock()
	if u == nil {
		return Status{State: "unknown", Auth: "none", Tools: []ToolInfo{}}
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.status
}

// Test (re)connects and lists tools. The returned Status says in words what
// went wrong, if anything.
func (s *Service) Test(ctx context.Context, c Connection) Status {
	s.Invalidate(c.ID)
	u := s.upstream(c)
	if _, err := u.ensure(ctx, true); err != nil {
		u.mu.Lock()
		defer u.mu.Unlock()
		return u.status
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.status
}

// Tools returns the upstream tools of a connection, starting it if needed.
func (s *Service) Tools(ctx context.Context, c Connection) ([]*mcp.Tool, error) {
	u := s.upstream(c)
	if _, err := u.ensure(ctx, false); err != nil {
		return nil, err
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.tools, nil
}

func (s *Service) upstream(c Connection) *upstream {
	fp := fingerprint(c)
	s.mu.Lock()
	u := s.upstreams[c.ID]
	if u != nil && u.fingerprint == fp {
		s.mu.Unlock()
		return u
	}
	nu := &upstream{svc: s, id: c.ID, conn: c, fingerprint: fp, status: Status{State: "unknown", Auth: "none", Tools: []ToolInfo{}}}
	s.upstreams[c.ID] = nu
	s.mu.Unlock()
	if u != nil { // settings changed
		u.close()
	}
	return nu
}

func (s *Service) janitor() {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-s.stop:
			return
		case <-t.C:
		}
		s.mu.Lock()
		var idle []*upstream
		for _, u := range s.upstreams {
			u.mu.Lock()
			if u.session != nil && time.Since(u.lastUsed) > s.opts.IdleTimeout {
				idle = append(idle, u)
			}
			u.mu.Unlock()
		}
		s.mu.Unlock()
		for _, u := range idle {
			u.mu.Lock()
			cs := u.session
			u.session = nil
			u.idle = cs
			u.mu.Unlock()
			if cs != nil {
				cs.Close()
			}
		}
	}
}

func (s *Service) logf(format string, args ...any) {
	if s.opts.Logger != nil {
		s.opts.Logger.Info(fmt.Sprintf(format, args...))
	}
}

func (s *Service) baseTransport() http.RoundTripper {
	if s.opts.HTTPTransport != nil {
		return s.opts.HTTPTransport
	}
	return http.DefaultTransport
}

func (s *Service) lookup(ctx context.Context, key mcpx.Key) (Connection, error) {
	if s.hooks.Lookup == nil {
		return Connection{}, ErrNotFound
	}
	c, err := s.hooks.Lookup(ctx, key.BotID, key.Sub)
	if err != nil {
		return Connection{}, err
	}
	if c.ID == "" {
		c.ID = key.Sub
	}
	return c, nil
}

// ListTools implements mcpx.Backend.
func (s *Service) ListTools(ctx context.Context, key mcpx.Key) ([]*mcp.Tool, error) {
	c, err := s.lookup(ctx, key)
	if err != nil {
		return nil, fmt.Errorf("this connection is not available to the bot: %w", err)
	}
	list, err := s.Tools(ctx, c)
	if err != nil {
		if known := s.knownTools(ctx, c, err); len(known) > 0 {
			return known, nil
		}
	}
	return list, err
}

// CallTool implements mcpx.Backend: approval, secrets, call, scrub, audit.
func (s *Service) CallTool(ctx context.Context, key mcpx.Key, call mcpx.ToolCall) (*mcp.CallToolResult, error) {
	c, err := s.lookup(ctx, key)
	if err != nil {
		return mcpx.ErrorResult("This connection is not available to you anymore."), nil
	}
	if g := call.Header.Get("X-Acorn-Group"); g != "" {
		ctx = context.WithValue(ctx, groupKey{}, g)
	}
	ctx = tools.WithRoutine(ctx, call.Header.Get(tools.RoutineHeader))
	ctx = tools.WithSide(ctx, call.Header.Get(tools.SideHeader))
	if t := call.Header.Get("X-Acorn-Task"); t != "" {
		ctx = context.WithValue(ctx, taskKey{}, t)
	}
	return s.Call(ctx, key.BotID, c, call.Name, call.Args, call.TurnID)
}

// fence marks a result as text of other people: a connection reads pages,
// mails and tickets that anybody can have written.
func (s *Service) fence(ctx context.Context, in ApprovalInput, res *mcp.CallToolResult) *mcp.CallToolResult {
	if res == nil || len(res.Content) == 0 || s.hooks.FromOutside == nil || ctx.Value(noWaitKey{}) != nil {
		return res // a watch compares the plain text with the last one
	}
	begin, end := s.hooks.FromOutside(ctx, in)
	if begin == "" {
		return res
	}
	out := *res
	out.Content = append(append([]mcp.Content{&mcp.TextContent{Text: begin}}, res.Content...), &mcp.TextContent{Text: end})
	return &out
}

type groupKey struct{}
type taskKey struct{}

// Call runs one tool call for a bot through the full pipeline. The native
// loop can use it directly, without HTTP.
func (s *Service) Call(ctx context.Context, botID string, c Connection, tool string, args json.RawMessage, turnID string) (*mcp.CallToolResult, error) {
	start := time.Now()
	if len(args) == 0 || string(args) == "null" {
		args = json.RawMessage("{}")
	}
	ev := AuditEvent{Time: start.UTC(), BotID: botID, ConnectionID: c.ID, ConnectionName: c.Name, Tool: tool, Args: args, TurnID: turnID}
	finish := func(res *mcp.CallToolResult, outcome, reason string) (*mcp.CallToolResult, error) {
		ev.Outcome, ev.Reason, ev.Duration = outcome, reason, time.Since(start)
		ev.Result = resultText(res, 2000)
		if s.hooks.Audit != nil {
			s.hooks.Audit(ctx, ev)
		}
		return res, nil
	}

	u, cs, err := s.ready(ctx, botID, c, turnID)
	if err != nil {
		return finish(mcpx.ErrorResult("The connection "+c.Name+" is not working: "+err.Error()), "failed", err.Error())
	}
	u.mu.Lock()
	var def *mcp.Tool
	for _, t := range u.tools {
		if t.Name == tool {
			def = t
		}
	}
	u.mu.Unlock()
	if def == nil {
		return finish(mcpx.ErrorResult(fmt.Sprintf("The connection %s has no tool %q.", c.Name, tool)), "failed", "unknown tool")
	}

	// (a) Approval, with the placeholders still in the arguments.
	if s.hooks.Approve != nil {
		ok, reason := s.hooks.Approve(ctx, ApprovalInput{
			BotID: botID, ConnectionID: c.ID, ConnectionName: c.Name, Tool: tool,
			Args: args, Annotations: mcpx.AnnotationsFromMCP(def.Annotations), TurnID: turnID,
			GroupID: groupOf(ctx), TaskID: taskOf(ctx),
		})
		if !ok {
			msg := "The user did not allow this call."
			if strings.HasPrefix(reason, "Acorn's safety check") {
				msg = reason
			} else if reason != "" {
				msg += " Reason: " + reason
			}
			return finish(mcpx.ErrorResult(msg), "denied", reason)
		}
	}

	// (b) Secrets go in just before the call.
	used := map[string]string{}
	resolve := func(ctx context.Context, name string) (string, error) {
		if s.hooks.ResolveSecret == nil {
			return "", errors.New("secrets are not set up")
		}
		return s.hooks.ResolveSecret(ctx, botID, name)
	}
	expanded, err := vault.ExpandJSON(ctx, args, resolve, used)
	if err != nil {
		var pe *vault.PlaceholderError
		msg := "The arguments could not be read: " + err.Error()
		if errors.As(err, &pe) {
			msg = fmt.Sprintf("The secret %s is not available to you. Use secrets_list to see the secrets you can use, or ask the user to add it.", pe.Name)
		}
		return finish(mcpx.ErrorResult(msg), "secret_error", err.Error())
	}
	ev.SecretsUsed = sortedKeys(used)

	res, callErr := cs.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: json.RawMessage(expanded)})
	if u.unauthorized(callErr) {
		// The server refused the token before it did anything: connect again
		// (with a refreshed token, or after a new sign-in) and repeat the call.
		u.markBroken(cs)
		if u2, cs2, err := s.ready(ctx, botID, c, turnID); err == nil {
			u, cs = u2, cs2
			res, callErr = cs.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: json.RawMessage(expanded)})
		} else {
			callErr = err
		}
	}

	// (c) Scrub with every secret this call or this bot could expose.
	scrubSet := map[string]string{}
	if s.hooks.BotSecrets != nil {
		if all, err := s.hooks.BotSecrets(ctx, botID); err == nil {
			for k, v := range all {
				scrubSet[k] = v
			}
		}
	}
	u.mu.Lock()
	for k, v := range u.secrets {
		scrubSet[k] = v
	}
	u.mu.Unlock()
	for k, v := range used {
		scrubSet[k] = v
	}
	sc := vault.NewScrubber(scrubSet)

	if callErr != nil {
		if errors.Is(callErr, mcp.ErrConnectionClosed) || ctx.Err() == nil && isTransportError(callErr) {
			u.markBroken(cs)
		}
		msg := sc.String(callErr.Error())
		// The server wrote this text, too.
		res, err := finish(mcpx.ErrorResult("The call to "+c.Name+" failed: "+msg), "failed", msg)
		return s.fence(ctx, ApprovalInput{BotID: botID, ConnectionID: c.ID, ConnectionName: c.Name, Tool: tool, Args: args,
			TurnID: turnID, GroupID: groupOf(ctx), TaskID: taskOf(ctx)}, res), err
	}
	res = ScrubResult(sc, res)
	outcome := "ok"
	if res.IsError {
		outcome = "tool_error"
	}
	res, _ = finish(res, outcome, "")
	return s.fence(ctx, ApprovalInput{BotID: botID, ConnectionID: c.ID, ConnectionName: c.Name, Tool: tool, Args: args,
		TurnID: turnID, GroupID: groupOf(ctx), TaskID: taskOf(ctx)}, res), nil
}

func isTransportError(err error) bool {
	msg := err.Error()
	return strings.Contains(msg, "connection closed") || strings.Contains(msg, "broken pipe") || strings.Contains(msg, "EOF")
}

func sortedKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// ScrubResult removes secrets from every text part of a tool result:
// text, embedded resource text, resource links, structured content and
// _meta. Binary data (images, audio, blobs) is left alone unless a secret
// appears in its base64 form.
func ScrubResult(sc *vault.Scrubber, res *mcp.CallToolResult) *mcp.CallToolResult {
	if sc.Empty() || res == nil {
		return res
	}
	out := &mcp.CallToolResult{IsError: res.IsError}
	if res.Meta != nil {
		out.Meta = scrubMeta(sc, res.Meta)
	}
	if res.StructuredContent != nil {
		out.StructuredContent = scrubAny(sc, res.StructuredContent)
	}
	for _, c := range res.Content {
		out.Content = append(out.Content, scrubContent(sc, c))
	}
	if out.Content == nil {
		out.Content = []mcp.Content{}
	}
	return out
}

func scrubMeta(sc *vault.Scrubber, m mcp.Meta) mcp.Meta {
	v, _ := scrubAny(sc, map[string]any(m)).(map[string]any)
	return mcp.Meta(v)
}

// scrubAny scrubs a value of any shape by a JSON round trip.
func scrubAny(sc *vault.Scrubber, v any) any {
	b, err := json.Marshal(v)
	if err != nil {
		return v
	}
	b, err = sc.JSON(b)
	if err != nil {
		return v
	}
	var out any
	if json.Unmarshal(b, &out) != nil {
		return v
	}
	return out
}

func scrubContent(sc *vault.Scrubber, c mcp.Content) mcp.Content {
	switch v := c.(type) {
	case *mcp.TextContent:
		n := *v
		n.Text = sc.String(v.Text)
		if v.Meta != nil {
			n.Meta = scrubMeta(sc, v.Meta)
		}
		return &n
	case *mcp.EmbeddedResource:
		n := *v
		if v.Resource != nil {
			r := *v.Resource
			r.Text = sc.String(r.Text)
			r.URI = sc.String(r.URI)
			r.Blob = scrubBinary(sc, r.Blob)
			n.Resource = &r
		}
		return &n
	case *mcp.ResourceLink:
		n := *v
		n.URI = sc.String(v.URI)
		n.Name = sc.String(v.Name)
		n.Title = sc.String(v.Title)
		n.Description = sc.String(v.Description)
		return &n
	case *mcp.ImageContent:
		n := *v
		n.Data = scrubBinary(sc, v.Data)
		return &n
	case *mcp.AudioContent:
		n := *v
		n.Data = scrubBinary(sc, v.Data)
		return &n
	default:
		// Unknown content kinds: if a secret shows in their JSON, replace
		// them with scrubbed JSON text.
		b, err := json.Marshal(c)
		if err != nil {
			return &mcp.TextContent{Text: "[content removed: it could not be checked for secrets]"}
		}
		if sc.Contains(string(b)) {
			clean, _ := sc.JSON(b)
			return &mcp.TextContent{Text: string(clean)}
		}
		return c
	}
}

// scrubBinary handles binary data that is really text (for example a text
// file sent as a blob). Real binary data never contains the raw text.
func scrubBinary(sc *vault.Scrubber, b []byte) []byte {
	if len(b) == 0 {
		return b
	}
	if s := string(b); sc.Contains(s) {
		return []byte(sc.String(s))
	}
	return b
}

func resultText(res *mcp.CallToolResult, max int) string {
	if res == nil {
		return ""
	}
	var sb strings.Builder
	for _, c := range res.Content {
		switch v := c.(type) {
		case *mcp.TextContent:
			sb.WriteString(v.Text)
			sb.WriteByte('\n')
		case *mcp.ImageContent:
			sb.WriteString("[image]\n")
		}
		if sb.Len() > max {
			break
		}
	}
	s := sb.String()
	if len(s) > max {
		s = s[:max] + "…"
	}
	return strings.TrimSpace(s)
}

func taskOf(ctx context.Context) string {
	t, _ := ctx.Value(taskKey{}).(string)
	return t
}

func groupOf(ctx context.Context) string {
	g, _ := ctx.Value(groupKey{}).(string)
	return g
}
