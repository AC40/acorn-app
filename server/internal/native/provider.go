// Package native is Acorn's built-in agent loop for API keys: streaming
// chat with Anthropic (Messages API) and OpenAI-compatible endpoints
// (OpenAI, OpenRouter, Google, custom), MCP tools plus built-in tools, and
// context compaction. It provides the runtime.Factory for Brain.Kind "api"
// and the ProviderService behind the /api/providers endpoints.
package native

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"acorn/internal/acp"
)

// Message is one chat message in provider-neutral form.
type Message struct {
	Role  string `json:"role"` // user|assistant
	Parts []Part `json:"parts"`
}

// Part is one content part.
type Part struct {
	Type string `json:"type"` // text|image|thinking|redacted_thinking|tool_use|tool_result

	Text string `json:"text,omitempty"`

	MimeType string `json:"mimeType,omitempty"` // image
	Data     string `json:"data,omitempty"`     // image base64; redacted_thinking data

	Signature string `json:"signature,omitempty"` // thinking

	ToolID   string          `json:"toolId,omitempty"`   // tool_use, tool_result
	ToolName string          `json:"toolName,omitempty"` // tool_use
	Input    json.RawMessage `json:"input,omitempty"`    // tool_use
	IsError  bool            `json:"isError,omitempty"`  // tool_result (Text holds the result)
	Images   []Part          `json:"images,omitempty"`   // tool_result images
}

// TextOf joins the text parts of a message.
func (m Message) TextOf() string {
	var b strings.Builder
	for _, p := range m.Parts {
		if p.Type == "text" {
			b.WriteString(p.Text)
		}
	}
	return b.String()
}

// ToolUses returns the tool_use parts.
func (m Message) ToolUses() []Part {
	var out []Part
	for _, p := range m.Parts {
		if p.Type == "tool_use" {
			out = append(out, p)
		}
	}
	return out
}

// ToolDef is a tool offered to the model.
type ToolDef struct {
	Name        string
	Description string
	Schema      json.RawMessage
}

// ChatRequest is one model call.
type ChatRequest struct {
	Model     string
	System    string
	Messages  []Message
	Tools     []ToolDef
	MaxTokens int
	// Effort is low|medium|high|xhigh|max ("" = provider default).
	Effort string
}

// StreamEvent is a streamed piece of the answer.
type StreamEvent struct {
	Type string // text|thinking
	Text string
}

// ChatUsage is token use of one call. InputTokens counts all input, cache
// reads and writes included. CostUSD is set (CostKnown) when the API
// reports what the call cost (OpenRouter).
type ChatUsage struct {
	InputTokens, OutputTokens         int
	CacheReadTokens, CacheWriteTokens int
	CostUSD                           float64
	CostKnown                         bool
}

// ChatResponse is the assistant message of one call.
type ChatResponse struct {
	Message    Message
	StopReason string // end_turn|tool_use|max_tokens|refusal
	Usage      ChatUsage
}

// Provider is a model API.
type Provider interface {
	Chat(ctx context.Context, req ChatRequest, onEvent func(StreamEvent)) (ChatResponse, error)
	Models(ctx context.Context) ([]acp.ModelInfo, error)
}

// APIError is an HTTP error from a provider.
type APIError struct {
	Status  int
	Type    string
	Code    string // the provider's own code, e.g. insufficient_quota
	Message string
}

func (e *APIError) Error() string {
	if e.Type != "" {
		return fmt.Sprintf("%s (HTTP %d, %s)", e.Message, e.Status, e.Type)
	}
	return fmt.Sprintf("%s (HTTP %d)", e.Message, e.Status)
}

// UserCode implements runtime.UserError.
func (e *APIError) UserCode() string {
	switch {
	case e.outOfCredit():
		return "provider_quota"
	case e.Status == 401 || e.Status == 403:
		return "provider_auth"
	case e.Status == 429:
		return "provider_rate_limited"
	case e.Status == 404:
		return "provider_model_not_found"
	}
	return "provider_error"
}

// UserMessage implements runtime.UserError.
func (e *APIError) UserMessage() string {
	switch e.UserCode() {
	case "provider_auth":
		return "The provider rejected the API key: " + e.Message
	case "provider_quota":
		return "The credit or the limit of this key is used up: " + e.Message
	case "provider_rate_limited":
		return "The provider is rate limiting this key: " + e.Message
	case "provider_model_not_found":
		return "The provider does not know this model: " + e.Message
	}
	return "The provider returned an error: " + e.Error()
}

// UserHint implements runtime.UserError.
func (e *APIError) UserHint() string {
	switch e.UserCode() {
	case "provider_auth":
		return "Open Settings › Agents & keys and check the key, or switch this bot to another brain."
	case "provider_quota":
		return "Add credit or raise the limit at the provider, or switch this bot to another brain."
	case "provider_rate_limited":
		return "Wait a bit and try again, or switch this bot to another brain."
	case "provider_model_not_found":
		return "Pick another model for this bot."
	}
	return "Try again. If it keeps failing, switch this bot to another brain."
}

// Retryable reports whether the call may succeed later.
func (e *APIError) Retryable() bool {
	return !e.outOfCredit() && (e.Status == 429 || e.Status == 408 || e.Status == 529 || e.Status >= 500)
}

func readAPIError(resp *http.Response) error {
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	e := &APIError{Status: resp.StatusCode, Message: strings.TrimSpace(string(b))}
	var env struct {
		Error json.RawMessage `json:"error"`
	}
	if json.Unmarshal(b, &env) == nil && len(env.Error) > 0 {
		var obj struct {
			Type    string `json:"type"`
			Code    any    `json:"code"`
			Message string `json:"message"`
		}
		if json.Unmarshal(env.Error, &obj) == nil && obj.Message != "" {
			e.Type, e.Message = obj.Type, obj.Message
			if c, ok := obj.Code.(string); ok {
				e.Code = c
			}
		} else {
			var s string
			if json.Unmarshal(env.Error, &s) == nil {
				e.Message = s
			}
		}
	}
	if e.Message == "" {
		e.Message = http.StatusText(resp.StatusCode)
	}
	if len(e.Message) > 1000 {
		e.Message = e.Message[:1000] + "…"
	}
	return e
}

// retryBase is the first retry delay; tests shorten it.
var retryBase = 2 * time.Second

// doWithRetry sends a request built by mk, retrying retryable errors before
// any body is read (up to 3 attempts).
func doWithRetry(ctx context.Context, client *http.Client, mk func() (*http.Request, error)) (*http.Response, error) {
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			select {
			case <-time.After(time.Duration(attempt*attempt) * retryBase):
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		req, err := mk()
		if err != nil {
			return nil, err
		}
		resp, err := client.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			lastErr = err
			continue
		}
		if resp.StatusCode == 200 {
			return resp, nil
		}
		err = readAPIError(resp)
		resp.Body.Close()
		if ae, ok := err.(*APIError); ok && ae.Retryable() {
			lastErr = err
			continue
		}
		return nil, err
	}
	return nil, lastErr
}

// sseEvent is one server-sent event.
type sseEvent struct {
	Event string
	Data  string
}

// readSSE calls fn for each event until EOF, an error, or fn returns false.
func readSSE(r io.Reader, fn func(sseEvent) bool) error {
	br := bufio.NewReaderSize(r, 1<<16)
	var ev sseEvent
	var data []string
	for {
		line, err := br.ReadString('\n')
		if len(line) > 0 {
			line = strings.TrimRight(line, "\r\n")
			switch {
			case line == "":
				if len(data) > 0 || ev.Event != "" {
					ev.Data = strings.Join(data, "\n")
					if !fn(ev) {
						return nil
					}
				}
				ev, data = sseEvent{}, nil
			case strings.HasPrefix(line, ":"):
			case strings.HasPrefix(line, "event:"):
				ev.Event = strings.TrimSpace(line[6:])
			case strings.HasPrefix(line, "data:"):
				data = append(data, strings.TrimPrefix(line[5:], " "))
			}
		}
		if err != nil {
			if err == io.EOF {
				if len(data) > 0 {
					ev.Data = strings.Join(data, "\n")
					fn(ev)
				}
				return nil
			}
			return err
		}
	}
}
