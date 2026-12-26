package native

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"sort"
	"strings"

	"acorn/internal/domain"
)

// Base URLs of OpenAI-compatible providers.
const (
	DefaultOpenAIURL     = "https://api.openai.com/v1"
	DefaultOpenRouterURL = "https://openrouter.ai/api/v1"
	DefaultGoogleURL     = "https://generativelanguage.googleapis.com/v1beta/openai"
)

// OpenAICompat talks to a Chat Completions endpoint with streaming. It
// serves OpenRouter, Google's OpenAI-compatible API and custom endpoints, and
// what of OpenAI the Responses API does not (responses.go).
type OpenAICompat struct {
	Kind    string // openai|openrouter|google|openai_compatible
	BaseURL string
	APIKey  string
	Client  *http.Client
}

func (o *OpenAICompat) base() string {
	if o.BaseURL != "" {
		return strings.TrimRight(o.BaseURL, "/")
	}
	switch o.Kind {
	case domain.ProviderOpenRouter:
		return DefaultOpenRouterURL
	case domain.ProviderGoogle:
		return DefaultGoogleURL
	}
	return DefaultOpenAIURL
}

func (o *OpenAICompat) headers(r *http.Request) {
	if o.APIKey != "" {
		r.Header.Set("Authorization", "Bearer "+o.APIKey)
	}
	r.Header.Set("Content-Type", "application/json")
	if o.Kind == domain.ProviderOpenRouter {
		r.Header.Set("X-Title", "Acorn")
	}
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

type oaRequest struct {
	Model         string           `json:"model"`
	Messages      []map[string]any `json:"messages"`
	Stream        bool             `json:"stream"`
	StreamOptions oaStreamOptions  `json:"stream_options"`
	Tools         []oaTool         `json:"tools,omitempty"`
	MaxTokens     int              `json:"max_completion_tokens,omitempty"`
	// OpenRouter has its own form for the effort, and adds the real cost of the
	// call to the usage when it is asked to.
	Effort    string       `json:"reasoning_effort,omitempty"`
	Reasoning *oaReasoning `json:"reasoning,omitempty"`
	Usage     *oaUsage     `json:"usage,omitempty"`
	Cache     *aType       `json:"cache_control,omitempty"` // for Claude (promptcache.go)
}

type oaStreamOptions struct {
	IncludeUsage bool `json:"include_usage"`
}

type oaReasoning struct {
	Effort string `json:"effort"`
}

type oaUsage struct {
	Include bool `json:"include"`
}

type oaTool struct {
	Type     string     `json:"type"`
	Function oaFunction `json:"function"`
}

type oaFunction struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Schema      json.RawMessage `json:"parameters"`
}

func (o *OpenAICompat) request(req ChatRequest) oaRequest {
	out := oaRequest{Model: req.Model, Messages: toOpenAI(req.System, req.Messages), Stream: true,
		StreamOptions: oaStreamOptions{IncludeUsage: true}, MaxTokens: req.MaxTokens}
	for _, t := range req.Tools {
		out.Tools = append(out.Tools, oaTool{"function", oaFunction(t)})
	}
	effort := ""
	if req.Effort != "" {
		effort = clampEffort(req.Effort)
	}
	if o.Kind != domain.ProviderOpenRouter {
		out.Effort = effort
		return out
	}
	out.Usage = &oaUsage{Include: true}
	if effort != "" {
		out.Reasoning = &oaReasoning{effort}
	}
	if o.claudeOnOpenRouter(req.Model) {
		markOpenRouter(&out, req.OneShot)
	}
	return out
}

// Chat implements Provider.
func (o *OpenAICompat) Chat(ctx context.Context, req ChatRequest, onEvent func(StreamEvent)) (ChatResponse, error) {
	resp, err := postStream(ctx, o.Client, o.base()+"/chat/completions", o.headers, o.request(req))
	if err != nil {
		return ChatResponse{}, err
	}
	return readAnswer(ctx, resp, &openaiStream{onEvent: onEvent, costs: o.Kind == domain.ProviderOpenRouter, calls: map[int]*oaPartial{}})
}

// openaiStream puts an answer together from its chunks.
type openaiStream struct {
	onEvent        func(StreamEvent)
	costs          bool // its costs are real, in dollars
	text, thinking strings.Builder
	calls          map[int]*oaPartial
	usage          ChatUsage
	finish         string
	done           bool
}

type oaPartial struct {
	id, name string
	args     strings.Builder
}

type oaChunk struct {
	Choices []struct {
		Delta        oaDelta `json:"delta"`
		FinishReason string  `json:"finish_reason"`
	} `json:"choices"`
	Usage *struct {
		PromptTokens        int `json:"prompt_tokens"`
		CompletionTokens    int `json:"completion_tokens"`
		PromptTokensDetails struct {
			CachedTokens     int `json:"cached_tokens"`
			CacheWriteTokens int `json:"cache_write_tokens"`
		} `json:"prompt_tokens_details"`
		Cost *float64 `json:"cost"`
	} `json:"usage"`
	Error *wireError `json:"error"`
}

type oaDelta struct {
	// Content is the text. While they think, the models of Mistral send a list
	// of parts here instead.
	Content          any          `json:"content"`
	ReasoningContent string       `json:"reasoning_content"`
	Reasoning        string       `json:"reasoning"`
	ToolCalls        []oaToolCall `json:"tool_calls"`
}

func (s *openaiStream) handle(data string) (done bool, err error) {
	if data == "[DONE]" {
		s.done = true
		return true, nil
	}
	var c oaChunk
	if json.Unmarshal([]byte(data), &c) != nil {
		return false, errBroken
	}
	if c.Error != nil {
		return true, c.Error.inStream()
	}
	if u := c.Usage; u != nil {
		s.usage = ChatUsage{InputTokens: u.PromptTokens, OutputTokens: u.CompletionTokens,
			CacheReadTokens: u.PromptTokensDetails.CachedTokens, CacheWriteTokens: u.PromptTokensDetails.CacheWriteTokens}
		if s.costs && u.Cost != nil {
			s.usage.CostUSD, s.usage.CostKnown = *u.Cost, true
		}
	}
	for _, ch := range c.Choices {
		s.add(ch.Delta)
		s.finish = cmp.Or(ch.FinishReason, s.finish)
	}
	return false, nil
}

func (s *openaiStream) add(d oaDelta) {
	thought := d.ReasoningContent + d.Reasoning
	s.thinking.WriteString(thought)
	text, _ := d.Content.(string)
	s.text.WriteString(text)
	if s.onEvent != nil && thought != "" {
		s.onEvent(StreamEvent{Type: "thinking", Text: thought})
	}
	if s.onEvent != nil && text != "" {
		s.onEvent(StreamEvent{Type: "text", Text: text})
	}
	for i, tc := range d.ToolCalls {
		if tc.Index != nil {
			i = *tc.Index
		}
		c := s.calls[i]
		if c == nil {
			c = &oaPartial{}
			s.calls[i] = c
		}
		c.id = cmp.Or(tc.ID, c.id)
		c.name += tc.Function.Name
		c.args.WriteString(tc.Function.Arguments)
	}
}

// whole: some endpoints end with a reason only, some with [DONE] only.
func (s *openaiStream) whole() bool { return s.done || s.finish != "" }

func (s *openaiStream) response() ChatResponse {
	out := ChatResponse{Message: Message{Role: "assistant"}, StopReason: "end_turn", Usage: s.usage}
	add := func(p Part) { out.Message.Parts = append(out.Message.Parts, p) }
	if s.thinking.Len() > 0 {
		add(Part{Type: "thinking", Text: s.thinking.String()})
	}
	if s.text.Len() > 0 {
		add(Part{Type: "text", Text: s.text.String()})
	}
	for n, i := range slices.Sorted(maps.Keys(s.calls)) {
		c := s.calls[i]
		add(Part{Type: "tool_use", ToolID: cmp.Or(c.id, fmt.Sprintf("call_%d", n)), ToolName: c.name, Input: toolInput(c.args.String())})
	}
	switch {
	case s.finish == "length":
		out.StopReason = "max_tokens"
	case s.finish == "content_filter":
		out.StopReason = "refusal"
	case len(s.calls) > 0:
		out.StopReason = "tool_use"
	}
	return out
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
func (o *OpenAICompat) Models(ctx context.Context) ([]domain.ModelInfo, error) {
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
	if err := askJSON(ctx, o.Client, o.base()+"/models", o.headers, nil, &body); err != nil {
		return nil, err
	}
	var out []domain.ModelInfo
	for _, m := range body.Data {
		id := strings.TrimPrefix(m.ID, "models/")
		if o.Kind == domain.ProviderOpenAI || o.Kind == domain.ProviderGoogle {
			if slices.ContainsFunc(nonChat, func(n string) bool { return strings.Contains(id, n) }) {
				continue
			}
		}
		if o.Kind == domain.ProviderOpenRouter && len(m.Supported) > 0 && !slices.Contains(m.Supported, "tools") {
			continue
		}
		mi := domain.ModelInfo{ID: id, Name: cmp.Or(m.Name, m.DisplayName, id), Options: []domain.ModelOption{}}
		if m.Description != "" {
			d := domain.Truncate(m.Description, 300)
			mi.Description = &d
		}
		if m.ContextLength > 0 {
			w := m.ContextLength
			mi.ContextWindow = &w
		}
		if reasoningModel(o.Kind, id, m.Supported) {
			mi.Options = []domain.ModelOption{{ID: "effort", Name: "Effort", Values: []string{"low", "medium", "high"}}}
		}
		out = append(out, mi)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func reasoningModel(kind, id string, supported []string) bool {
	if slices.Contains(supported, "reasoning") {
		return true
	}
	switch kind {
	case domain.ProviderOpenAI:
		return openAIReasons(id)
	case domain.ProviderGoogle:
		return strings.Contains(id, "2.5") || strings.Contains(id, "gemini-3")
	}
	return false
}
