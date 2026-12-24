package native

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"

	"acorn/internal/acp"
)

// Base URLs of OpenAI-compatible providers.
const (
	DefaultOpenAIURL     = "https://api.openai.com/v1"
	DefaultOpenRouterURL = "https://openrouter.ai/api/v1"
	DefaultGoogleURL     = "https://generativelanguage.googleapis.com/v1beta/openai"
)

// OpenAICompat talks to a Chat Completions endpoint with streaming. It
// serves OpenAI, OpenRouter, Google's OpenAI-compatible API and custom
// endpoints.
type OpenAICompat struct {
	Kind    string // openai|openrouter|google|openai_compatible
	BaseURL string
	APIKey  string
	Client  *http.Client
	// ExtraHeaders are sent on every request.
	ExtraHeaders map[string]string
}

func (o *OpenAICompat) base() string {
	if o.BaseURL != "" {
		return strings.TrimRight(o.BaseURL, "/")
	}
	switch o.Kind {
	case "openrouter":
		return DefaultOpenRouterURL
	case "google":
		return DefaultGoogleURL
	}
	return DefaultOpenAIURL
}

func (o *OpenAICompat) headers(r *http.Request) {
	if o.APIKey != "" {
		r.Header.Set("Authorization", "Bearer "+o.APIKey)
	}
	r.Header.Set("Content-Type", "application/json")
	if o.Kind == "openrouter" {
		r.Header.Set("X-Title", "Acorn")
	}
	for k, v := range o.ExtraHeaders {
		r.Header.Set(k, v)
	}
}

func (o *OpenAICompat) client() *http.Client {
	if o.Client != nil {
		return o.Client
	}
	return http.DefaultClient
}

type oaToolCall struct {
	Index    *int   `json:"index,omitempty"`
	ID       string `json:"id,omitempty"`
	Type     string `json:"type,omitempty"`
	Function struct {
		Name      string `json:"name,omitempty"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

func toOpenAI(system string, msgs []Message) []map[string]any {
	var out []map[string]any
	if system != "" {
		out = append(out, map[string]any{"role": "system", "content": system})
	}
	for _, m := range msgs {
		if m.Role == "assistant" {
			msg := map[string]any{"role": "assistant"}
			text := m.TextOf()
			var calls []oaToolCall
			for _, p := range m.ToolUses() {
				c := oaToolCall{ID: p.ToolID, Type: "function"}
				c.Function.Name = p.ToolName
				c.Function.Arguments = string(p.Input)
				if c.Function.Arguments == "" {
					c.Function.Arguments = "{}"
				}
				calls = append(calls, c)
			}
			if text != "" || len(calls) == 0 {
				msg["content"] = text
			} else {
				msg["content"] = nil
			}
			if len(calls) > 0 {
				msg["tool_calls"] = calls
			}
			out = append(out, msg)
			continue
		}
		// User message: tool results become role "tool" messages, the rest
		// one user message.
		var content []map[string]any
		for _, p := range m.Parts {
			switch p.Type {
			case "tool_result":
				c := p.Text
				if p.IsError {
					c = "Error: " + c
				}
				out = append(out, map[string]any{"role": "tool", "tool_call_id": p.ToolID, "content": c})
				// Tool messages cannot hold images; send them as user content.
				for _, im := range p.Images {
					content = append(content, map[string]any{"type": "image_url", "image_url": map[string]any{"url": "data:" + im.MimeType + ";base64," + im.Data}})
				}
			case "text":
				if p.Text != "" {
					content = append(content, map[string]any{"type": "text", "text": p.Text})
				}
			case "image":
				content = append(content, map[string]any{"type": "image_url", "image_url": map[string]any{"url": "data:" + p.MimeType + ";base64," + p.Data}})
			}
		}
		if len(content) == 1 && content[0]["type"] == "text" {
			out = append(out, map[string]any{"role": "user", "content": content[0]["text"]})
		} else if len(content) > 0 {
			out = append(out, map[string]any{"role": "user", "content": content})
		}
	}
	return out
}

// Chat implements Provider.
func (o *OpenAICompat) Chat(ctx context.Context, req ChatRequest, onEvent func(StreamEvent)) (ChatResponse, error) {
	body := map[string]any{
		"model":          req.Model,
		"messages":       toOpenAI(req.System, req.Messages),
		"stream":         true,
		"stream_options": map[string]any{"include_usage": true},
	}
	if o.Kind == "openrouter" {
		// OpenRouter adds the real cost of the call to the usage.
		body["usage"] = map[string]any{"include": true}
	}
	if len(req.Tools) > 0 {
		var tools []map[string]any
		for _, t := range req.Tools {
			tools = append(tools, map[string]any{"type": "function", "function": map[string]any{"name": t.Name, "description": t.Description, "parameters": t.Schema}})
		}
		body["tools"] = tools
	}
	if req.Effort != "" {
		switch o.Kind {
		case "openrouter":
			body["reasoning"] = map[string]any{"effort": clampEffort(req.Effort)}
		default:
			body["reasoning_effort"] = clampEffort(req.Effort)
		}
	}
	if req.MaxTokens > 0 {
		body["max_completion_tokens"] = req.MaxTokens
	}
	b, err := json.Marshal(body)
	if err != nil {
		return ChatResponse{}, err
	}
	resp, err := doWithRetry(ctx, o.client(), func() (*http.Request, error) {
		r, err := http.NewRequestWithContext(ctx, "POST", o.base()+"/chat/completions", bytes.NewReader(b))
		if err != nil {
			return nil, err
		}
		o.headers(r)
		r.Header.Set("Accept", "text/event-stream")
		return r, nil
	})
	if err != nil {
		return ChatResponse{}, err
	}
	defer resp.Body.Close()

	var text, thinking strings.Builder
	type call struct {
		id, name string
		args     strings.Builder
	}
	calls := map[int]*call{}
	var order []int
	out := ChatResponse{Message: Message{Role: "assistant"}}
	finish := ""
	var streamErr error
	err = readSSE(resp.Body, func(ev sseEvent) bool {
		if ev.Data == "[DONE]" {
			return false
		}
		var c struct {
			Choices []struct {
				Delta struct {
					Content          *string      `json:"content"`
					ReasoningContent string       `json:"reasoning_content"`
					Reasoning        string       `json:"reasoning"`
					ToolCalls        []oaToolCall `json:"tool_calls"`
				} `json:"delta"`
				FinishReason *string `json:"finish_reason"`
			} `json:"choices"`
			Usage *struct {
				PromptTokens        int `json:"prompt_tokens"`
				CompletionTokens    int `json:"completion_tokens"`
				PromptTokensDetails *struct {
					CachedTokens     int `json:"cached_tokens"`
					CacheWriteTokens int `json:"cache_write_tokens"`
				} `json:"prompt_tokens_details"`
				Cost *float64 `json:"cost"`
			} `json:"usage"`
			Error *struct {
				Message string `json:"message"`
				Type    string `json:"type"`
			} `json:"error"`
		}
		if json.Unmarshal([]byte(ev.Data), &c) != nil {
			return true
		}
		if c.Error != nil {
			streamErr = &APIError{Status: 200, Type: c.Error.Type, Message: c.Error.Message}
			return false
		}
		if c.Usage != nil {
			out.Usage = ChatUsage{InputTokens: c.Usage.PromptTokens, OutputTokens: c.Usage.CompletionTokens}
			if d := c.Usage.PromptTokensDetails; d != nil {
				out.Usage.CacheReadTokens, out.Usage.CacheWriteTokens = d.CachedTokens, d.CacheWriteTokens
			}
			if c.Usage.Cost != nil && o.Kind == "openrouter" {
				out.Usage.CostUSD, out.Usage.CostKnown = *c.Usage.Cost, true
			}
		}
		for _, ch := range c.Choices {
			d := ch.Delta
			if r := d.ReasoningContent + d.Reasoning; r != "" {
				thinking.WriteString(r)
				if onEvent != nil {
					onEvent(StreamEvent{Type: "thinking", Text: r})
				}
			}
			if d.Content != nil && *d.Content != "" {
				text.WriteString(*d.Content)
				if onEvent != nil {
					onEvent(StreamEvent{Type: "text", Text: *d.Content})
				}
			}
			for i, tc := range d.ToolCalls {
				idx := i
				if tc.Index != nil {
					idx = *tc.Index
				}
				cur := calls[idx]
				if cur == nil {
					cur = &call{}
					calls[idx] = cur
					order = append(order, idx)
				}
				if tc.ID != "" {
					cur.id = tc.ID
				}
				if tc.Function.Name != "" {
					cur.name += tc.Function.Name
				}
				cur.args.WriteString(tc.Function.Arguments)
			}
			if ch.FinishReason != nil && *ch.FinishReason != "" {
				finish = *ch.FinishReason
			}
		}
		return true
	})
	if err == nil {
		err = streamErr
	}
	if thinking.Len() > 0 {
		out.Message.Parts = append(out.Message.Parts, Part{Type: "thinking", Text: thinking.String()})
	}
	if text.Len() > 0 {
		out.Message.Parts = append(out.Message.Parts, Part{Type: "text", Text: text.String()})
	}
	sort.Ints(order)
	for n, idx := range order {
		c := calls[idx]
		args := strings.TrimSpace(c.args.String())
		if args == "" {
			args = "{}"
		}
		id := c.id
		if id == "" {
			id = fmt.Sprintf("call_%d", n)
		}
		out.Message.Parts = append(out.Message.Parts, Part{Type: "tool_use", ToolID: id, ToolName: c.name, Input: json.RawMessage(args)})
	}
	if err != nil {
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
		return out, err
	}
	switch finish {
	case "tool_calls", "function_call":
		out.StopReason = "tool_use"
	case "length":
		out.StopReason = "max_tokens"
	case "content_filter":
		out.StopReason = "refusal"
	default:
		out.StopReason = "end_turn"
		if len(order) > 0 {
			out.StopReason = "tool_use"
		}
	}
	return out, nil
}

func clampEffort(e string) string {
	switch e {
	case "xhigh", "max":
		return "high"
	case "minimal", "low", "medium", "high":
		return e
	}
	return "medium"
}

// nonChat filters OpenAI model ids that cannot chat.
var nonChat = []string{"embedding", "whisper", "tts", "dall-e", "moderation", "davinci", "babbage", "transcribe", "image", "realtime", "audio", "search", "sora", "computer-use"}

// Models implements Provider.
func (o *OpenAICompat) Models(ctx context.Context) ([]acp.ModelInfo, error) {
	resp, err := doWithRetry(ctx, o.client(), func() (*http.Request, error) {
		r, err := http.NewRequestWithContext(ctx, "GET", o.base()+"/models", nil)
		if err != nil {
			return nil, err
		}
		o.headers(r)
		return r, nil
	})
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var body struct {
		Data []struct {
			ID            string   `json:"id"`
			Name          string   `json:"name"`
			DisplayName   string   `json:"display_name"`
			Description   string   `json:"description"`
			ContextLength int      `json:"context_length"`
			Supported     []string `json:"supported_parameters"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return nil, err
	}
	var out []acp.ModelInfo
	for _, m := range body.Data {
		id := strings.TrimPrefix(m.ID, "models/")
		if o.Kind == "openai" || o.Kind == "google" {
			skip := false
			for _, n := range nonChat {
				if strings.Contains(id, n) {
					skip = true
				}
			}
			if skip {
				continue
			}
		}
		if o.Kind == "openrouter" && len(m.Supported) > 0 && !contains(m.Supported, "tools") {
			continue
		}
		mi := acp.ModelInfo{ID: id, Name: firstOf(m.Name, m.DisplayName, id), Options: []acp.ModelOption{}}
		if m.Description != "" {
			d := m.Description
			if len(d) > 300 {
				d = d[:300] + "…"
			}
			mi.Description = &d
		}
		if m.ContextLength > 0 {
			w := m.ContextLength
			mi.ContextWindow = &w
		} else if w := defaultWindow(o.Kind, id); w > 0 {
			mi.ContextWindow = &w
		}
		if reasoningModel(o.Kind, id, m.Supported) {
			mi.Options = []acp.ModelOption{{ID: "effort", Name: "Effort", Values: []string{"low", "medium", "high"}}}
		}
		out = append(out, mi)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func reasoningModel(kind, id string, supported []string) bool {
	if contains(supported, "reasoning") {
		return true
	}
	switch kind {
	case "openai":
		return strings.HasPrefix(id, "o") || strings.HasPrefix(id, "gpt-5")
	case "google":
		return strings.Contains(id, "2.5") || strings.Contains(id, "gemini-3")
	}
	return false
}

func contains(ss []string, s string) bool {
	for _, x := range ss {
		if x == s {
			return true
		}
	}
	return false
}

func firstOf(ss ...string) string {
	for _, s := range ss {
		if s != "" {
			return s
		}
	}
	return ""
}
