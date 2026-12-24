package mcpx

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// BridgeOptions tune RunBridgeWith.
type BridgeOptions struct {
	// HTTPClient is used for all requests. Default: a client without timeout
	// (tool calls may run for a long time).
	HTTPClient *http.Client
	// Header adds headers to every request (for example X-Acorn-Turn-Id).
	Header http.Header
	// Stderr receives diagnostics. Default: discarded.
	Stderr io.Writer
}

// RunBridge proxies a stdio MCP client (newline-delimited JSON-RPC on stdin
// and stdout) to the Streamable HTTP endpoint serverURL, with token as the
// bearer token. It is a transparent pump: every message is forwarded as is,
// so all MCP features work. It returns when stdin ends or ctx is done.
//
// serverURL is the full endpoint URL, for example
// http://host:7777/mcp/bots/<botId>.
func RunBridge(ctx context.Context, serverURL, token string, stdin io.Reader, stdout io.Writer) error {
	return RunBridgeWith(ctx, serverURL, token, stdin, stdout, BridgeOptions{})
}

// RunBridgeWith is RunBridge with options.
func RunBridgeWith(ctx context.Context, serverURL, token string, stdin io.Reader, stdout io.Writer, o BridgeOptions) error {
	if o.HTTPClient == nil {
		o.HTTPClient = &http.Client{}
	}
	if o.Stderr == nil {
		o.Stderr = io.Discard
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	b := &bridge{url: serverURL, token: token, out: stdout, o: o, ctx: ctx}

	lines := make(chan []byte)
	readErr := make(chan error, 1)
	go func() {
		r := bufio.NewReaderSize(stdin, 1<<16)
		for {
			line, err := r.ReadBytes('\n')
			if len(bytes.TrimSpace(line)) > 0 {
				select {
				case lines <- line:
				case <-ctx.Done():
					return
				}
			}
			if err != nil {
				if errors.Is(err, io.EOF) {
					err = nil
				}
				readErr <- err
				return
			}
		}
	}()

	var wg sync.WaitGroup
	defer func() {
		// Let running calls finish their responses, then end the session.
		wg.Wait()
		b.deleteSession()
	}()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-readErr:
			return err
		case line := <-lines:
			msg := bytes.TrimSpace(line)
			info := inspect(msg)
			if info.isInitialize {
				// Initialize must finish (session id) before anything else.
				b.post(msg, info)
				continue
			}
			wg.Add(1)
			go func() {
				defer wg.Done()
				b.post(msg, info)
			}()
		}
	}
}

type bridge struct {
	url   string
	token string
	out   io.Writer
	o     BridgeOptions
	ctx   context.Context

	mu         sync.Mutex
	sessionID  string
	protocol   string
	sseStarted bool
	writeMu    sync.Mutex
}

type msgInfo struct {
	id           json.RawMessage // nil for notifications and responses
	isInitialize bool
}

func inspect(msg []byte) msgInfo {
	var m struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
	}
	if json.Unmarshal(msg, &m) != nil {
		return msgInfo{}
	}
	info := msgInfo{isInitialize: m.Method == "initialize"}
	if m.Method != "" && len(m.ID) > 0 && string(m.ID) != "null" {
		info.id = m.ID
	}
	return info
}

func (b *bridge) newRequest(ctx context.Context, method string, body []byte) (*http.Request, error) {
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, b.url, rd)
	if err != nil {
		return nil, err
	}
	for k, vs := range b.o.Header {
		for _, v := range vs {
			req.Header.Add(k, v)
		}
	}
	req.Header.Set("Authorization", "Bearer "+b.token)
	b.mu.Lock()
	if b.sessionID != "" {
		req.Header.Set("Mcp-Session-Id", b.sessionID)
	}
	if b.protocol != "" {
		req.Header.Set("Mcp-Protocol-Version", b.protocol)
	}
	b.mu.Unlock()
	return req, nil
}

func (b *bridge) post(msg []byte, info msgInfo) {
	req, err := b.newRequest(b.ctx, http.MethodPost, msg)
	if err != nil {
		b.fail(info, err.Error())
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	resp, err := b.o.HTTPClient.Do(req)
	if err != nil {
		b.fail(info, "cannot reach the Acorn server: "+err.Error())
		return
	}
	defer resp.Body.Close()
	if info.isInitialize {
		if sid := resp.Header.Get("Mcp-Session-Id"); sid != "" {
			b.mu.Lock()
			b.sessionID = sid
			b.mu.Unlock()
		}
	}
	switch {
	case resp.StatusCode == http.StatusAccepted || resp.StatusCode == http.StatusNoContent:
		return
	case resp.StatusCode >= 300:
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		msg := fmt.Sprintf("Acorn server answered HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
		if resp.StatusCode == http.StatusUnauthorized {
			msg = "Acorn server rejected the bot token (HTTP 401). Check ACORN_BOT_TOKEN."
		}
		fmt.Fprintln(b.o.Stderr, "acorn mcp-bridge:", msg)
		b.fail(info, msg)
		return
	}
	ct := resp.Header.Get("Content-Type")
	if strings.HasPrefix(ct, "text/event-stream") {
		b.readSSE(resp.Body, info)
	} else {
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			b.fail(info, err.Error())
			return
		}
		if len(bytes.TrimSpace(body)) > 0 {
			b.deliver(body, info)
		}
	}
	if info.isInitialize {
		b.startStandaloneSSE()
	}
}

// deliver writes one message to stdout and notes the protocol version from
// an initialize result.
func (b *bridge) deliver(data []byte, info msgInfo) {
	if info.isInitialize {
		var r struct {
			Result struct {
				ProtocolVersion string `json:"protocolVersion"`
			} `json:"result"`
		}
		if json.Unmarshal(data, &r) == nil && r.Result.ProtocolVersion != "" {
			b.mu.Lock()
			b.protocol = r.Result.ProtocolVersion
			b.mu.Unlock()
		}
	}
	var buf bytes.Buffer
	if err := json.Compact(&buf, data); err != nil {
		fmt.Fprintln(b.o.Stderr, "acorn mcp-bridge: dropped a message that is not JSON:", err)
		return
	}
	buf.WriteByte('\n')
	b.writeMu.Lock()
	defer b.writeMu.Unlock()
	b.out.Write(buf.Bytes())
}

func (b *bridge) fail(info msgInfo, msg string) {
	if info.id == nil {
		return
	}
	resp, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      info.id,
		"error":   map[string]any{"code": -32000, "message": msg},
	})
	b.deliver(resp, msgInfo{})
}

// readSSE delivers each event's data as one message.
func (b *bridge) readSSE(r io.Reader, info msgInfo) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 32<<20)
	var data []byte
	flush := func() {
		if len(bytes.TrimSpace(data)) > 0 {
			b.deliver(data, info)
		}
		data = data[:0]
	}
	for sc.Scan() {
		line := sc.Text()
		switch {
		case line == "":
			flush()
		case strings.HasPrefix(line, "data:"):
			if len(data) > 0 {
				data = append(data, '\n')
			}
			data = append(data, strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " ")...)
		}
	}
	flush()
}

// startStandaloneSSE opens the GET stream for messages the server sends on
// its own (notifications). Servers may refuse it (405); then it stops.
func (b *bridge) startStandaloneSSE() {
	b.mu.Lock()
	if b.sseStarted || b.sessionID == "" {
		b.mu.Unlock()
		return
	}
	b.sseStarted = true
	b.mu.Unlock()
	go func() {
		delay := time.Second
		for b.ctx.Err() == nil {
			req, err := b.newRequest(b.ctx, http.MethodGet, nil)
			if err != nil {
				return
			}
			req.Header.Set("Accept", "text/event-stream")
			resp, err := b.o.HTTPClient.Do(req)
			if err != nil {
				select {
				case <-time.After(delay):
				case <-b.ctx.Done():
					return
				}
				delay = min(delay*2, 30*time.Second)
				continue
			}
			if resp.StatusCode != http.StatusOK {
				resp.Body.Close()
				return
			}
			delay = time.Second
			b.readSSE(resp.Body, msgInfo{})
			resp.Body.Close()
		}
	}()
}

func (b *bridge) deleteSession() {
	b.mu.Lock()
	sid := b.sessionID
	b.mu.Unlock()
	if sid == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := b.newRequest(ctx, http.MethodDelete, nil)
	if err != nil {
		return
	}
	if resp, err := b.o.HTTPClient.Do(req); err == nil {
		resp.Body.Close()
	}
}
