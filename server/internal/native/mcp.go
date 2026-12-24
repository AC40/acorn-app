package native

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"acorn/internal/acp"
	"acorn/internal/runtime"
)

// headerTransport adds fixed headers to every request.
type headerTransport struct {
	base    http.RoundTripper
	headers map[string]string
}

func (t *headerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	for k, v := range t.headers {
		r.Header.Set(k, v)
	}
	return t.base.RoundTrip(r)
}

// mcpConn is one connected MCP server.
type mcpConn struct {
	name    string
	session *mcp.ClientSession
}

var toolNameRe = regexp.MustCompile(`[^a-zA-Z0-9_-]+`)

// modelToolName builds a model-safe tool name "<server>__<tool>" (≤64).
func modelToolName(server, name string) string {
	n := toolNameRe.ReplaceAllString(server, "_") + "__" + toolNameRe.ReplaceAllString(name, "_")
	if len(n) > 64 {
		n = n[:64]
	}
	return n
}

// connectMCP connects to the servers and returns their tools. Servers that
// fail are reported through warn and skipped.
func connectMCP(ctx context.Context, servers []runtime.MCPServer, env []string, clientVersion string, wrap runtime.WrapFunc, warn func(string)) ([]*mcpConn, []*tool) {
	var conns []*mcpConn
	var tools []*tool
	used := map[string]bool{}
	for _, s := range servers {
		cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		conn, err := dialMCP(cctx, s, env, clientVersion, wrap)
		if err != nil {
			cancel()
			warn(fmt.Sprintf("MCP server %q is not available: %v", s.Name, err))
			continue
		}
		res, err := conn.session.ListTools(cctx, nil)
		cancel()
		if err != nil {
			_ = conn.session.Close()
			warn(fmt.Sprintf("MCP server %q did not list its tools: %v", s.Name, err))
			continue
		}
		conns = append(conns, conn)
		for _, t := range res.Tools {
			tools = append(tools, mcpTool(conn, t, used))
		}
	}
	return conns, tools
}

func dialMCP(ctx context.Context, s runtime.MCPServer, env []string, clientVersion string, wrap runtime.WrapFunc) (*mcpConn, error) {
	client := mcp.NewClient(&mcp.Implementation{Name: "acorn", Version: clientVersion}, nil)
	var transport mcp.Transport
	if s.URL != "" {
		hc := &http.Client{Transport: &headerTransport{base: http.DefaultTransport, headers: s.Headers}}
		transport = &mcp.StreamableClientTransport{Endpoint: s.URL, HTTPClient: hc, MaxRetries: 2, DisableStandaloneSSE: true}
	} else if s.Command != "" {
		name, args := wrap.Apply(s.Command, s.Args)
		cmd := exec.Command(name, args...)
		cmd.Env = acp.BuildEnv(env, s.Env)
		cmd.Stderr = os.Stderr
		transport = &mcp.CommandTransport{Command: cmd}
	} else {
		return nil, fmt.Errorf("no URL or command")
	}
	sess, err := client.Connect(ctx, transport, nil)
	if err != nil {
		return nil, err
	}
	return &mcpConn{name: s.Name, session: sess}, nil
}

func mcpTool(conn *mcpConn, t *mcp.Tool, used map[string]bool) *tool {
	name := modelToolName(conn.name, t.Name)
	for i := 2; used[name]; i++ {
		name = fmt.Sprintf("%s_%d", modelToolName(conn.name, t.Name), i)
	}
	used[name] = true
	sch, _ := json.Marshal(t.InputSchema)
	if len(sch) == 0 || string(sch) == "null" {
		sch = []byte(`{"type":"object","properties":{}}`)
	}
	kind := "mcp"
	if conn.name == "acorn" {
		kind = "acorn"
		if strings.HasPrefix(t.Name, "computer_") {
			kind = "computer"
		}
	}
	desc := t.Description
	if desc == "" {
		desc = t.Title
	}
	title := t.Title
	if title == "" && t.Annotations != nil {
		title = t.Annotations.Title
	}
	if title == "" {
		title = t.Name
	}
	return &tool{
		def:    ToolDef{Name: name, Description: desc, Schema: sch},
		kind:   kind,
		server: conn.name,
		name:   t.Name,
		// Approvals for MCP tools happen in Acorn's gateway / MCP server.
		ask:   false,
		title: func(json.RawMessage) string { return title },
		run: func(ctx context.Context, args json.RawMessage) toolResult {
			var a any
			if len(args) > 0 {
				_ = json.Unmarshal(args, &a)
			}
			res, err := conn.session.CallTool(ctx, &mcp.CallToolParams{Name: t.Name, Arguments: a})
			if err != nil {
				return toolResult{Text: err.Error(), IsError: true}
			}
			var parts []string
			var images []Part
			for _, c := range res.Content {
				switch c := c.(type) {
				case *mcp.TextContent:
					parts = append(parts, c.Text)
				case *mcp.ImageContent:
					images = append(images, Part{Type: "image", MimeType: c.MIMEType, Data: base64.StdEncoding.EncodeToString(c.Data)})
					parts = append(parts, fmt.Sprintf("[image %s attached]", c.MIMEType))
				default:
					b, _ := json.Marshal(c)
					parts = append(parts, string(b))
				}
			}
			if len(parts) == 0 && res.StructuredContent != nil {
				b, _ := json.Marshal(res.StructuredContent)
				parts = append(parts, string(b))
			}
			return toolResult{Text: clip(strings.Join(parts, "\n")), IsError: res.IsError, Images: images}
		},
	}
}
