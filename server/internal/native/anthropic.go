package native

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"acorn/internal/acp"
)

// DefaultAnthropicURL is the Anthropic API base.
const DefaultAnthropicURL = "https://api.anthropic.com"

// Anthropic talks to the Messages API with streaming.
type Anthropic struct {
	BaseURL string
	APIKey  string
	Client  *http.Client
}

// anthropicLegacyThinking lists model id parts that predate adaptive
// thinking; Acorn sends no thinking config for them.
var anthropicLegacyThinking = []string{"claude-3", "-4-5", "-4-1", "opus-4-0", "sonnet-4-0", "claude-opus-4-2025", "claude-sonnet-4-2025"}

func anthropicAdaptive(model string) bool {
	for _, p := range anthropicLegacyThinking {
		if strings.Contains(model, p) {
			return false
		}
	}
	return strings.HasPrefix(model, "claude-")
}

func (a *Anthropic) base() string {
	if a.BaseURL != "" {
		return strings.TrimRight(a.BaseURL, "/")
	}
	return DefaultAnthropicURL
}

func (a *Anthropic) headers(req *http.Request) {
	req.Header.Set("x-api-key", a.APIKey)
	req.Header.Set("anthropic-version", "2023-06-01")
	req.Header.Set("content-type", "application/json")
}

type aBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text,omitempty"`
	Source    *aSource        `json:"source,omitempty"`
	Thinking  *string         `json:"thinking,omitempty"`
	Signature string          `json:"signature,omitempty"`
	Data      string          `json:"data,omitempty"`
	ID        string          `json:"id,omitempty"`
	Name      string          `json:"name,omitempty"`
	Input     json.RawMessage `json:"input,omitempty"`
	ToolUseID string          `json:"tool_use_id,omitempty"`
	Content   any             `json:"content,omitempty"`
	IsError   bool            `json:"is_error,omitempty"`
}

type aSource struct {
	Type      string `json:"type"`
	MediaType string `json:"media_type"`
	Data      string `json:"data"`
}

func toAnthropic(msgs []Message) []map[string]any {
	var out []map[string]any
	for _, m := range msgs {
		var blocks []aBlock
		for _, p := range m.Parts {
			switch p.Type {
			case "text":
				if p.Text == "" {
					continue
				}
				blocks = append(blocks, aBlock{Type: "text", Text: p.Text})
			case "image":
				blocks = append(blocks, aBlock{Type: "image", Source: &aSource{Type: "base64", MediaType: p.MimeType, Data: p.Data}})
			case "thinking":
				t := p.Text
				blocks = append(blocks, aBlock{Type: "thinking", Thinking: &t, Signature: p.Signature})
			case "redacted_thinking":
				blocks = append(blocks, aBlock{Type: "redacted_thinking", Data: p.Data})
			case "tool_use":
				in := p.Input
				if len(in) == 0 || !json.Valid(in) {
					in = json.RawMessage("{}")
				}
				blocks = append(blocks, aBlock{Type: "tool_use", ID: p.ToolID, Name: p.ToolName, Input: in})
			case "tool_result":
				c := p.Text
				if c == "" {
					c = "(no output)"
				}
				var content any = c
				if len(p.Images) > 0 {
					arr := []aBlock{{Type: "text", Text: c}}
					for _, im := range p.Images {
						arr = append(arr, aBlock{Type: "image", Source: &aSource{Type: "base64", MediaType: im.MimeType, Data: im.Data}})
					}
					content = arr
				}
				blocks = append(blocks, aBlock{Type: "tool_result", ToolUseID: p.ToolID, Content: content, IsError: p.IsError})
			}
		}
		if len(blocks) == 0 {
			blocks = []aBlock{{Type: "text", Text: "(empty)"}}
		}
		out = append(out, map[string]any{"role": m.Role, "content": blocks})
	}
	return out
}

// Chat implements Provider.
func (a *Anthropic) Chat(ctx context.Context, req ChatRequest, onEvent func(StreamEvent)) (ChatResponse, error) {
	body := map[string]any{
		"model":      req.Model,
		"max_tokens": req.MaxTokens,
		"messages":   toAnthropic(req.Messages),
		"stream":     true,
	}
	if req.MaxTokens == 0 {
		body["max_tokens"] = 32000
	}
	if req.System != "" {
		body["system"] = req.System
	}
	if len(req.Tools) > 0 {
		var tools []map[string]any
		for _, t := range req.Tools {
			tools = append(tools, map[string]any{"name": t.Name, "description": t.Description, "input_schema": t.Schema})
		}
		body["tools"] = tools
	}
	if anthropicAdaptive(req.Model) {
		body["thinking"] = map[string]any{"type": "adaptive", "display": "summarized"}
		if req.Effort != "" {
			body["output_config"] = map[string]any{"effort": req.Effort}
		}
	}
	b, err := json.Marshal(body)
	if err != nil {
		return ChatResponse{}, err
	}
	client := a.Client
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := doWithRetry(ctx, client, func() (*http.Request, error) {
		r, err := http.NewRequestWithContext(ctx, "POST", a.base()+"/v1/messages", bytes.NewReader(b))
		if err != nil {
			return nil, err
		}
		a.headers(r)
		r.Header.Set("accept", "text/event-stream")
		return r, nil
	})
	if err != nil {
		return ChatResponse{}, err
	}
	defer resp.Body.Close()

	out := ChatResponse{Message: Message{Role: "assistant"}}
	type partial struct {
		part Part
		json strings.Builder
	}
	var blocks []*partial
	var streamErr error
	err = readSSE(resp.Body, func(ev sseEvent) bool {
		var e struct {
			Type    string `json:"type"`
			Index   int    `json:"index"`
			Message struct {
				Usage struct {
					InputTokens              int `json:"input_tokens"`
					CacheReadInputTokens     int `json:"cache_read_input_tokens"`
					CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
				} `json:"usage"`
			} `json:"message"`
			ContentBlock aBlock `json:"content_block"`
			Delta        struct {
				Type        string `json:"type"`
				Text        string `json:"text"`
				Thinking    string `json:"thinking"`
				Signature   string `json:"signature"`
				PartialJSON string `json:"partial_json"`
				StopReason  string `json:"stop_reason"`
			} `json:"delta"`
			Usage struct {
				OutputTokens int `json:"output_tokens"`
			} `json:"usage"`
			Error struct {
				Type    string `json:"type"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal([]byte(ev.Data), &e) != nil {
			return true
		}
		switch e.Type {
		case "message_start":
			u := e.Message.Usage
			out.Usage.InputTokens = u.InputTokens + u.CacheReadInputTokens + u.CacheCreationInputTokens
			out.Usage.CacheReadTokens, out.Usage.CacheWriteTokens = u.CacheReadInputTokens, u.CacheCreationInputTokens
		case "content_block_start":
			p := &partial{}
			cb := e.ContentBlock
			switch cb.Type {
			case "text":
				p.part = Part{Type: "text", Text: cb.Text}
			case "thinking":
				p.part = Part{Type: "thinking", Signature: cb.Signature}
				if cb.Thinking != nil {
					p.part.Text = *cb.Thinking
				}
			case "redacted_thinking":
				p.part = Part{Type: "redacted_thinking", Data: cb.Data}
			case "tool_use":
				p.part = Part{Type: "tool_use", ToolID: cb.ID, ToolName: cb.Name}
			default:
				p.part = Part{Type: "ignore"}
			}
			for len(blocks) <= e.Index {
				blocks = append(blocks, nil)
			}
			blocks[e.Index] = p
		case "content_block_delta":
			if e.Index >= len(blocks) || blocks[e.Index] == nil {
				return true
			}
			p := blocks[e.Index]
			switch e.Delta.Type {
			case "text_delta":
				p.part.Text += e.Delta.Text
				if onEvent != nil && e.Delta.Text != "" {
					onEvent(StreamEvent{Type: "text", Text: e.Delta.Text})
				}
			case "thinking_delta":
				p.part.Text += e.Delta.Thinking
				if onEvent != nil && e.Delta.Thinking != "" {
					onEvent(StreamEvent{Type: "thinking", Text: e.Delta.Thinking})
				}
			case "signature_delta":
				p.part.Signature += e.Delta.Signature
			case "input_json_delta":
				p.json.WriteString(e.Delta.PartialJSON)
			}
		case "message_delta":
			if e.Delta.StopReason != "" {
				out.StopReason = e.Delta.StopReason
			}
			if e.Usage.OutputTokens > 0 {
				out.Usage.OutputTokens = e.Usage.OutputTokens
			}
		case "error":
			streamErr = &APIError{Status: 200, Type: e.Error.Type, Message: e.Error.Message}
			return false
		case "message_stop":
			return false
		}
		return true
	})
	if err == nil {
		err = streamErr
	}
	for _, p := range blocks {
		if p == nil || p.part.Type == "ignore" {
			continue
		}
		if p.part.Type == "tool_use" {
			s := strings.TrimSpace(p.json.String())
			if s == "" {
				s = "{}"
			}
			p.part.Input = json.RawMessage(s)
		}
		out.Message.Parts = append(out.Message.Parts, p.part)
	}
	if err != nil {
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
		return out, err
	}
	if out.StopReason == "" {
		return out, fmt.Errorf("anthropic: stream ended without a stop reason")
	}
	if out.StopReason == "stop_sequence" || out.StopReason == "pause_turn" {
		out.StopReason = "end_turn"
	}
	return out, nil
}

// Models implements Provider.
func (a *Anthropic) Models(ctx context.Context) ([]acp.ModelInfo, error) {
	client := a.Client
	if client == nil {
		client = http.DefaultClient
	}
	var out []acp.ModelInfo
	after := ""
	for page := 0; page < 10; page++ {
		url := a.base() + "/v1/models?limit=1000"
		if after != "" {
			url += "&after_id=" + after
		}
		resp, err := doWithRetry(ctx, client, func() (*http.Request, error) {
			r, err := http.NewRequestWithContext(ctx, "GET", url, nil)
			if err != nil {
				return nil, err
			}
			a.headers(r)
			return r, nil
		})
		if err != nil {
			return nil, err
		}
		var body struct {
			Data []struct {
				ID             string `json:"id"`
				DisplayName    string `json:"display_name"`
				MaxInputTokens int    `json:"max_input_tokens"`
			} `json:"data"`
			HasMore bool   `json:"has_more"`
			LastID  string `json:"last_id"`
		}
		err = json.NewDecoder(resp.Body).Decode(&body)
		resp.Body.Close()
		if err != nil {
			return nil, err
		}
		for _, m := range body.Data {
			mi := acp.ModelInfo{ID: m.ID, Name: m.DisplayName, Options: effortOptions(anthropicAdaptive(m.ID))}
			if mi.Name == "" {
				mi.Name = m.ID
			}
			if m.MaxInputTokens > 0 {
				w := m.MaxInputTokens
				mi.ContextWindow = &w
			}
			out = append(out, mi)
		}
		if !body.HasMore || body.LastID == "" {
			break
		}
		after = body.LastID
	}
	return out, nil
}

func effortOptions(on bool) []acp.ModelOption {
	if !on {
		return []acp.ModelOption{}
	}
	return []acp.ModelOption{{ID: "effort", Name: "Effort", Values: []string{"low", "medium", "high", "xhigh", "max"}, Default: ""}}
}
