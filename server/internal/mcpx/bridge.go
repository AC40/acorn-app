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
	"net/url"
	"reflect"
	"strings"
	"sync"
	"time"
)

func RunBridge(ctx context.Context, serverURL, token string, header http.Header, stdin io.Reader, stdout, stderr io.Writer) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	b := &bridge{url: serverURL, token: token, header: header, out: stdout, stderr: stderr, ctx: ctx}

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
			m := inspect(bytes.TrimSpace(line))
			if m.initialize {
				b.openBeforeOthers(m)
				continue
			}
			wg.Go(func() { b.forward(m) })
		}
	}
}

type bridge struct {
	url    string
	token  string
	header http.Header
	out    io.Writer
	stderr io.Writer
	ctx    context.Context

	writeMu sync.Mutex

	renewMu sync.Mutex
	mu      sync.Mutex
	session session
	first   message
}

type session struct{ id, protocol string }

func (b *bridge) current() session {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.session
}

type message struct {
	raw        []byte
	id         json.RawMessage
	initialize bool
}

func inspect(raw []byte) message {
	var m struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
	}
	if json.Unmarshal(raw, &m) != nil {
		return message{raw: raw}
	}
	out := message{raw: raw, initialize: m.Method == "initialize"}
	if m.Method != "" && len(m.ID) > 0 && string(m.ID) != "null" {
		out.id = m.ID
	}
	return out
}

var errLost = errors.New("the Acorn server closed the session")

func (b *bridge) openBeforeOthers(m message) {
	b.mu.Lock()
	b.first = m
	b.mu.Unlock()
	if err := b.initialize(m, b.deliver); err != nil {
		b.fail(m, err)
	}
}

func (b *bridge) forward(m message) {
	s := b.current()
	err := b.post(m, s, b.deliver)
	if errors.Is(err, errLost) {
		if err = b.renew(s); err == nil {
			err = b.post(m, b.current(), b.deliver)
		}
	}
	if err != nil {
		b.fail(m, err)
	}
}

func (b *bridge) renew(lost session) error {
	b.renewMu.Lock()
	defer b.renewMu.Unlock()
	if b.current() != lost {
		return nil
	}
	b.mu.Lock()
	first := b.first
	b.mu.Unlock()
	if err := b.initialize(first, func([]byte) {}); err != nil {
		return err
	}
	return b.post(message{raw: []byte(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)}, b.current(), b.deliver)
}

func (b *bridge) initialize(m message, deliver func([]byte)) error {
	resp, err := b.do(b.ctx, http.MethodPost, m.raw, session{})
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	s := session{id: resp.Header.Get("Mcp-Session-Id")}
	err = readAnswer(resp, m, func(data []byte) {
		var r struct {
			Result struct {
				ProtocolVersion string `json:"protocolVersion"`
			} `json:"result"`
		}
		if json.Unmarshal(data, &r) == nil && r.Result.ProtocolVersion != "" {
			s.protocol = r.Result.ProtocolVersion
			b.mu.Lock()
			b.session = s
			b.mu.Unlock()
		}
		deliver(data)
	})
	if err == nil && s.id != "" {
		go b.listen(s)
	}
	return err
}

func (b *bridge) post(m message, s session, deliver func([]byte)) error {
	resp, err := b.do(b.ctx, http.MethodPost, m.raw, s)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return readAnswer(resp, m, deliver)
}

func (b *bridge) do(ctx context.Context, method string, body []byte, s session) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, b.url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	for k, vs := range b.header {
		req.Header[k] = vs
	}
	req.Header.Set("Authorization", "Bearer "+b.token)
	if s.id != "" {
		req.Header.Set("Mcp-Session-Id", s.id)
	}
	if s.protocol != "" {
		req.Header.Set("Mcp-Protocol-Version", s.protocol)
	}
	req.Header.Set("Accept", "text/event-stream")
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("cannot reach the Acorn server: %w", err)
	}
	if resp.StatusCode < 300 {
		return resp, nil
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNotFound && s.id != "":
		return nil, errLost
	case resp.StatusCode == http.StatusUnauthorized:
		return nil, errors.New("the Acorn server rejected the bot token (HTTP 401); check ACORN_BOT_TOKEN")
	}
	text, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	return nil, fmt.Errorf("the Acorn server answered HTTP %d: %s", resp.StatusCode, bytes.TrimSpace(text))
}

func readAnswer(resp *http.Response, m message, deliver func([]byte)) error {
	answered := m.id == nil
	take := func(data []byte) {
		answered = answered || answers(data, m.id)
		deliver(data)
	}
	var err error
	if strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		err = readSSE(resp.Body, take)
	} else {
		var body []byte
		if body, err = io.ReadAll(resp.Body); err == nil && len(bytes.TrimSpace(body)) > 0 {
			take(body)
		}
	}
	switch {
	case answered:
		return nil
	case err != nil:
		return fmt.Errorf("the connection to Acorn broke off before the answer: %w", err)
	}
	return errors.New("the connection to Acorn broke off before the answer")
}

func answers(data []byte, id json.RawMessage) bool {
	var r struct {
		ID     any    `json:"id"`
		Method string `json:"method"`
	}
	var want any
	return json.Unmarshal(data, &r) == nil && r.Method == "" && json.Unmarshal(id, &want) == nil && reflect.DeepEqual(r.ID, want)
}

func (b *bridge) deliver(data []byte) {
	var buf bytes.Buffer
	if err := json.Compact(&buf, data); err != nil {
		b.note("dropped a message that is not JSON: " + err.Error())
		return
	}
	buf.WriteByte('\n')
	b.writeMu.Lock()
	defer b.writeMu.Unlock()
	b.out.Write(buf.Bytes())
}

func (b *bridge) note(text string) { fmt.Fprintln(b.stderr, "acorn mcp-bridge:", text) }

func (b *bridge) fail(m message, err error) {
	b.note(err.Error())
	if m.id == nil {
		return
	}
	resp, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      m.id,
		"error":   map[string]any{"code": -32000, "message": err.Error()},
	})
	b.deliver(resp)
}

func readSSE(r io.Reader, deliver func([]byte)) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 32<<20)
	var data []byte
	for sc.Scan() {
		line := sc.Text()
		switch {
		case line == "":
			if len(bytes.TrimSpace(data)) > 0 {
				deliver(data)
			}
			data = data[:0]
		case strings.HasPrefix(line, "data:"):
			if len(data) > 0 {
				data = append(data, '\n')
			}
			data = append(data, strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " ")...)
		}
	}
	return sc.Err()
}

func (b *bridge) listen(s session) {
	delay := time.Second
	for b.current() == s {
		start := time.Now()
		resp, err := b.do(b.ctx, http.MethodGet, nil, s)
		var broken *url.Error
		if err == nil {
			_ = readSSE(resp.Body, b.deliver)
			resp.Body.Close()
		} else if !errors.As(err, &broken) {
			return
		}
		if time.Since(start) > time.Minute {
			delay = time.Second
		}
		select {
		case <-time.After(delay):
		case <-b.ctx.Done():
			return
		}
		delay = min(delay*2, 30*time.Second)
	}
}

func (b *bridge) deleteSession() {
	s := b.current()
	if s.id == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if resp, err := b.do(ctx, http.MethodDelete, nil, s); err == nil {
		resp.Body.Close()
	}
}
