package native

import (
	"cmp"
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"acorn/internal/domain"
)

const DefaultAnthropicURL = "https://api.anthropic.com"

type Anthropic struct {
	Kind    string
	BaseURL string
	APIKey  string
	Client  *http.Client
}

var anthropicLegacyThinking = []string{"claude-3", "-4-5", "-4-1", "opus-4-0", "sonnet-4-0", "claude-opus-4-2025", "claude-sonnet-4-2025"}

func anthropicAdaptive(model string) bool {
	for _, p := range anthropicLegacyThinking {
		if strings.Contains(model, p) {
			return false
		}
	}
	return strings.HasPrefix(model, "claude-")
}

func (a *Anthropic) ownEndpoint() bool { return a.Kind == domain.ProviderAnthropicCompatible }

func (a *Anthropic) base() string {
	if a.BaseURL == "" {
		return DefaultAnthropicURL
	}
	base := strings.TrimRight(a.BaseURL, "/")
	if a.ownEndpoint() {
		base = strings.TrimSuffix(strings.TrimSuffix(base, "/messages"), "/v1")
	}
	return base
}

func (a *Anthropic) headers(req *http.Request) {
	switch {
	case !a.ownEndpoint():
		req.Header.Set("x-api-key", a.APIKey)
	case a.APIKey != "":
		req.Header.Set("x-api-key", a.APIKey)
		req.Header.Set("Authorization", "Bearer "+a.APIKey)
	}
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
	Cache     *aType          `json:"cache_control,omitempty"`
}

type aType struct {
	Type string `json:"type"`
}

type aSource struct {
	Type      string `json:"type"`
	MediaType string `json:"media_type"`
	Data      string `json:"data"`
}

type aMessage struct {
	Role    string   `json:"role"`
	Content []aBlock `json:"content"`
}

func toAnthropic(msgs []Message) []aMessage {
	var out []aMessage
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
		out = append(out, aMessage{m.Role, blocks})
	}
	return out
}

type aRequest struct {
	Model        string     `json:"model"`
	MaxTokens    int        `json:"max_tokens"`
	System       []aBlock   `json:"system,omitempty"`
	Messages     []aMessage `json:"messages"`
	Tools        []aTool    `json:"tools,omitempty"`
	Thinking     *aThinking `json:"thinking,omitempty"`
	OutputConfig *aOutput   `json:"output_config,omitempty"`
	Stream       bool       `json:"stream"`
}

type aTool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Schema      json.RawMessage `json:"input_schema"`
	Cache       *aType          `json:"cache_control,omitempty"`
}

type aThinking struct {
	Type    string `json:"type"`
	Display string `json:"display"`
}

type aOutput struct {
	Effort string `json:"effort"`
}

func anthropicRequest(req ChatRequest) aRequest {
	out := aRequest{Model: req.Model, MaxTokens: cmp.Or(req.MaxTokens, 32000), Messages: toAnthropic(req.Messages), Stream: true}
	if req.System != "" {
		out.System = []aBlock{{Type: "text", Text: req.System, Cache: cacheHere}}
	}
	for _, t := range req.Tools {
		out.Tools = append(out.Tools, aTool{Name: t.Name, Description: t.Description, Schema: t.Schema})
	}
	if anthropicAdaptive(req.Model) {
		out.Thinking = &aThinking{"adaptive", "summarized"}
		if req.Effort != "" {
			out.OutputConfig = &aOutput{req.Effort}
		}
	}
	if n := len(out.Tools); n > 0 {
		out.Tools[n-1].Cache = cacheHere
	}
	if n := len(out.Messages); n > 0 && !req.OneShot {
		last := out.Messages[n-1].Content
		last[len(last)-1].Cache = cacheHere
	}
	return out
}

func (a *Anthropic) Chat(ctx context.Context, req ChatRequest, onEvent func(StreamEvent)) (ChatResponse, error) {
	resp, err := postStream(ctx, a.Client, a.base()+"/v1/messages", a.headers, anthropicRequest(req))
	if err != nil {
		return ChatResponse{}, err
	}
	return readAnswer(ctx, resp, &anthropicStream{onEvent: onEvent})
}

type anthropicStream struct {
	onEvent func(StreamEvent)
	stop    string
	ended   bool
	tokens  aTokens
	blocks  map[int]*aPartial
	order   []int
}

type aTokens struct {
	InputTokens              int `json:"input_tokens"`
	CacheReadInputTokens     int `json:"cache_read_input_tokens"`
	CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
	OutputTokens             int `json:"output_tokens"`
}

func (u *aTokens) raiseTo(next aTokens) {
	u.InputTokens = max(u.InputTokens, next.InputTokens)
	u.CacheReadInputTokens = max(u.CacheReadInputTokens, next.CacheReadInputTokens)
	u.CacheCreationInputTokens = max(u.CacheCreationInputTokens, next.CacheCreationInputTokens)
	u.OutputTokens = max(u.OutputTokens, next.OutputTokens)
}

func (u aTokens) chatUsage() ChatUsage {
	return ChatUsage{InputTokens: u.InputTokens + u.CacheReadInputTokens + u.CacheCreationInputTokens, OutputTokens: u.OutputTokens,
		CacheReadTokens: u.CacheReadInputTokens, CacheWriteTokens: u.CacheCreationInputTokens}
}

type aPartial struct {
	Part
	input strings.Builder
}

type aEvent struct {
	Type    string `json:"type"`
	Index   int    `json:"index"`
	Message struct {
		Usage aTokens `json:"usage"`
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
	Usage aTokens   `json:"usage"`
	Error wireError `json:"error"`
}

func (s *anthropicStream) handle(data string) (done bool, err error) {
	var e aEvent
	if json.Unmarshal([]byte(data), &e) != nil {
		return false, errBroken
	}
	switch e.Type {
	case "message_start":
		s.tokens.raiseTo(e.Message.Usage)
	case "content_block_start":
		s.start(e.Index, e.ContentBlock)
	case "content_block_delta":
		p := s.blocks[e.Index]
		if p == nil {
			return false, nil
		}
		p.Text += e.Delta.Text + e.Delta.Thinking
		p.Signature += e.Delta.Signature
		p.input.WriteString(e.Delta.PartialJSON)
		if s.onEvent != nil && e.Delta.Text != "" {
			s.onEvent(StreamEvent{Type: "text", Text: e.Delta.Text})
		}
		if s.onEvent != nil && e.Delta.Thinking != "" {
			s.onEvent(StreamEvent{Type: "thinking", Text: e.Delta.Thinking})
		}
	case "message_delta":
		s.stop = cmp.Or(e.Delta.StopReason, s.stop)
		s.tokens.raiseTo(e.Usage)
	case "error":
		return true, e.Error.inStream()
	case "message_stop":
		s.ended = true
		return true, nil
	}
	return false, nil
}

func (s *anthropicStream) whole() bool { return s.stop != "" || s.ended }

func (s *anthropicStream) start(index int, b aBlock) {
	p := &aPartial{}
	switch b.Type {
	case "text":
		p.Part = Part{Type: "text", Text: b.Text}
	case "thinking":
		p.Part = Part{Type: "thinking", Signature: b.Signature}
		if b.Thinking != nil {
			p.Text = *b.Thinking
		}
	case "redacted_thinking":
		p.Part = Part{Type: "redacted_thinking", Data: b.Data}
	case "tool_use":
		p.Part = Part{Type: "tool_use", ToolID: b.ID, ToolName: b.Name, Input: b.Input}
	default:
		return
	}
	if s.blocks == nil {
		s.blocks = map[int]*aPartial{}
	}
	s.blocks[index] = p
	s.order = append(s.order, index)
}

func (s *anthropicStream) response() ChatResponse {
	out := ChatResponse{Message: Message{Role: "assistant"}, StopReason: s.stop, Usage: s.tokens.chatUsage()}
	if s.stop == "stop_sequence" || s.stop == "pause_turn" {
		out.StopReason = "end_turn"
	}
	if s.stop == "model_context_window_exceeded" {
		out.StopReason = "max_tokens"
	}
	for _, i := range s.order {
		p := s.blocks[i]
		if p.Type == "tool_use" {
			if streamed := strings.TrimSpace(p.input.String()); streamed != "" || !json.Valid(p.Input) {
				p.Input = toolInput(streamed)
			}
		}
		out.Message.Parts = append(out.Message.Parts, p.Part)
	}
	if out.StopReason == "" && s.ended {
		out.StopReason = "end_turn"
		if len(out.Message.ToolUses()) > 0 {
			out.StopReason = "tool_use"
		}
	}
	return out
}

func (a *Anthropic) Models(ctx context.Context) ([]domain.ModelInfo, error) {
	var out []domain.ModelInfo
	after := ""
	for page := 0; page < 10; page++ {
		url := a.base() + "/v1/models?limit=1000"
		if after != "" {
			url += "&after_id=" + after
		}
		var body struct {
			Data []struct {
				ID             string `json:"id"`
				DisplayName    string `json:"display_name"`
				Name           string `json:"name"`
				MaxInputTokens int    `json:"max_input_tokens"`
				ContextLength  int    `json:"context_length"`
			} `json:"data"`
			HasMore bool   `json:"has_more"`
			LastID  string `json:"last_id"`
		}
		if err := askJSON(ctx, a.Client, url, a.headers, nil, &body); err != nil {
			return nil, err
		}
		for _, m := range body.Data {
			if m.ID == "" {
				continue
			}
			mi := domain.ModelInfo{ID: m.ID, Name: cmp.Or(m.DisplayName, m.Name, m.ID), Options: effortOptions(anthropicAdaptive(m.ID))}
			if w := cmp.Or(m.MaxInputTokens, m.ContextLength); w > 0 {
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

func effortOptions(on bool) []domain.ModelOption {
	if !on {
		return []domain.ModelOption{}
	}
	return []domain.ModelOption{{ID: "effort", Name: "Effort", Values: []string{"low", "medium", "high", "xhigh", "max"}, Default: ""}}
}
