package main

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
)

type fakeProvider struct {
	URL   string
	reply func(chat) (string, []toolUse)
	srv   *http.Server

	mu     sync.Mutex
	calls  int
	missed []string
}

type chat struct {
	System  string
	User    string
	Results string
	Calls   int
	Tools   []string
}

type toolUse struct {
	Name string
	Args map[string]any
}

func startFakeProvider(reply func(chat) (string, []toolUse)) (*fakeProvider, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	p := &fakeProvider{URL: "http://" + ln.Addr().String(), reply: reply}
	p.srv = &http.Server{Handler: http.HandlerFunc(p.serve)}
	go func() { _ = p.srv.Serve(ln) }()
	return p, nil
}

func (p *fakeProvider) Stop() { _ = p.srv.Close() }

func (p *fakeProvider) Missed() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.missed)
}

type messageText string

func (t *messageText) UnmarshalJSON(b []byte) error {
	var s string
	if json.Unmarshal(b, &s) == nil {
		*t = messageText(s)
		return nil
	}
	var parts []struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(b, &parts); err != nil {
		return err
	}
	for _, x := range parts {
		*t += messageText(x.Text + "\n")
	}
	return nil
}

func (p *fakeProvider) serve(w http.ResponseWriter, req *http.Request) {
	if strings.HasSuffix(req.URL.Path, "/models") {
		_, _ = w.Write([]byte(`{"object":"list","data":[{"id":"scripted","object":"model","supported_parameters":["tools"]}]}`))
		return
	}
	var in struct {
		Stream   bool `json:"stream"`
		Messages []struct {
			Role      string            `json:"role"`
			Content   messageText       `json:"content"`
			ToolCalls []json.RawMessage `json:"tool_calls"`
		} `json:"messages"`
		Tools []struct {
			Function struct {
				Name string `json:"name"`
			} `json:"function"`
		} `json:"tools"`
	}
	if err := json.NewDecoder(req.Body).Decode(&in); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	var c chat
	for _, m := range in.Messages {
		switch m.Role {
		case "system":
			c.System = string(m.Content)
		case "user":
			c.User, c.Results, c.Calls = string(m.Content), "", 0
		case "assistant":
			c.Calls += len(m.ToolCalls)
		case "tool":
			c.Results += string(m.Content) + "\n"
		}
	}
	for _, t := range in.Tools {
		c.Tools = append(c.Tools, t.Function.Name)
	}
	text, calls := p.reply(c)
	msg, end := map[string]any{"role": "assistant", "content": text}, "stop"
	if len(calls) > 0 && len(c.Tools) > 0 {
		msg["tool_calls"], end = p.wire(calls, c.Tools), "tool_calls"
	}
	use := map[string]any{"prompt_tokens": 100, "completion_tokens": 10}
	if !in.Stream {
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"index": 0, "message": msg, "finish_reason": end}}, "usage": use})
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	for _, x := range []map[string]any{{"index": 0, "delta": msg}, {"index": 0, "delta": map[string]any{}, "finish_reason": end}} {
		b, _ := json.Marshal(map[string]any{"choices": []any{x}, "usage": use})
		fmt.Fprintf(w, "data: %s\n\n", b)
	}
	fmt.Fprint(w, "data: [DONE]\n\n")
}

func (p *fakeProvider) wire(calls []toolUse, tools []string) []map[string]any {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []map[string]any
	for i, c := range calls {
		name := c.Name
		if at := slices.IndexFunc(tools, func(t string) bool { return t == c.Name || strings.HasSuffix(t, "__"+c.Name) }); at >= 0 {
			name = tools[at]
		} else {
			p.missed = append(p.missed, c.Name)
		}
		args, _ := json.Marshal(c.Args)
		p.calls++
		out = append(out, map[string]any{"index": i, "id": fmt.Sprintf("call_%d", p.calls), "type": "function", "function": map[string]any{"name": name, "arguments": string(args)}})
	}
	return out
}
