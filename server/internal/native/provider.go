package native

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"acorn/internal/domain"
)

type Message struct {
	Role  string `json:"role"`
	Parts []Part `json:"parts"`
}

type Part struct {
	Type string `json:"type"`

	Text string `json:"text,omitempty"`

	MimeType string `json:"mimeType,omitempty"`
	Data     string `json:"data,omitempty"`

	Signature string `json:"signature,omitempty"`

	ToolID   string          `json:"toolId,omitempty"`
	ToolName string          `json:"toolName,omitempty"`
	Input    json.RawMessage `json:"input,omitempty"`
	IsError  bool            `json:"isError,omitempty"`
	Images   []Part          `json:"images,omitempty"`

	Item json.RawMessage `json:"item,omitempty"`
}

func (m Message) TextOf() string {
	var b strings.Builder
	for _, p := range m.Parts {
		if p.Type == "text" {
			b.WriteString(p.Text)
		}
	}
	return b.String()
}

func (m Message) ToolUses() []Part {
	var out []Part
	for _, p := range m.Parts {
		if p.Type == "tool_use" {
			out = append(out, p)
		}
	}
	return out
}

type ToolDef struct {
	Name        string
	Description string
	Schema      json.RawMessage
}

type ChatRequest struct {
	Model     string
	System    string
	Messages  []Message
	Tools     []ToolDef
	MaxTokens int
	Effort    string
	OneShot   bool
}

type StreamEvent struct {
	Type string
	Text string
}

type ChatUsage struct {
	InputTokens, OutputTokens         int
	CacheReadTokens, CacheWriteTokens int
	CostUSD                           float64
	CostKnown                         bool
	FeeUSD                            float64
}

type ChatResponse struct {
	Message    Message
	StopReason string
	Usage      ChatUsage
}

type Provider interface {
	Chat(ctx context.Context, req ChatRequest, onEvent func(StreamEvent)) (ChatResponse, error)
	Models(ctx context.Context) ([]domain.ModelInfo, error)
}

func toolInput(s string) json.RawMessage {
	return json.RawMessage(cmp.Or(strings.TrimSpace(s), "{}"))
}

type APIError struct {
	Status  int
	Type    string
	Code    string
	Message string
}

func (e *APIError) Error() string {
	if e.Type != "" {
		return fmt.Sprintf("%s (HTTP %d, %s)", e.Message, e.Status, e.Type)
	}
	return fmt.Sprintf("%s (HTTP %d)", e.Message, e.Status)
}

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

func (e *APIError) UserHint() string {
	switch e.UserCode() {
	case "provider_auth":
		return "Open Settings › Brains and check the key, or switch this bot to another brain."
	case "provider_quota":
		return "Add credit or raise the limit at the provider, or switch this bot to another brain."
	case "provider_rate_limited":
		return "Wait a bit and try again, or switch this bot to another brain."
	case "provider_model_not_found":
		return "Pick another model for this bot."
	}
	return "Try again. If it keeps failing, switch this bot to another brain."
}

func (e *APIError) Retryable() bool {
	return !e.outOfCredit() && (e.Status == 429 || e.Status == 408 || e.Status == 529 || e.Status >= 500 && e.Status != http.StatusNotImplemented)
}

type wireError struct {
	Type    string `json:"type"`
	Code    any    `json:"code"` // a name, or at OpenRouter a status
	Message string `json:"message"`

	Metadata struct {
		ErrorType string `json:"error_type"`
	} `json:"metadata"`
}

func (w wireError) apiError(status int) *APIError {
	e := &APIError{Status: status, Type: w.Type, Message: domain.Truncate(w.Message, 1000)}
	e.Code, _ = w.Code.(string)
	e.Code = cmp.Or(e.Code, w.Metadata.ErrorType)
	return e
}

var streamStatus = map[string]int{
	"invalid_request_error": 400, "authentication_error": 401, "billing_error": 402, "permission_error": 403, "not_found_error": 404,
	"rate_limit_error": 429, "rate_limit_exceeded": 429, "insufficient_quota": 429,
	"api_error": 500, "server_error": 500, "timeout_error": 504, "overloaded_error": 529,
}

func (w wireError) inStream() *APIError {
	name, _ := w.Code.(string)
	number, _ := w.Code.(float64)
	return w.apiError(cmp.Or(int(number), streamStatus[name], streamStatus[w.Type], http.StatusOK))
}

func readAPIError(resp *http.Response) *APIError {
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	w := wireError{Message: strings.TrimSpace(string(b))}
	var env struct {
		Error json.RawMessage `json:"error"`
	}
	if json.Unmarshal(b, &env) == nil {
		var obj wireError
		var text string
		if json.Unmarshal(env.Error, &obj) == nil && obj.Message != "" {
			w = obj
		} else if json.Unmarshal(env.Error, &text) == nil && text != "" {
			w.Message = text
		}
	}
	w.Message = cmp.Or(w.Message, http.StatusText(resp.StatusCode))
	return w.apiError(resp.StatusCode)
}

var retryBase = 2 * time.Second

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
		ae := readAPIError(resp)
		resp.Body.Close()
		if !ae.Retryable() {
			return nil, ae
		}
		lastErr = ae
	}
	return nil, lastErr
}

func send(ctx context.Context, client *http.Client, url string, headers func(*http.Request), body any) (*http.Response, error) {
	method, raw := "GET", []byte(nil)
	if body != nil {
		method = "POST"
		var err error
		if raw, err = json.Marshal(body); err != nil {
			return nil, err
		}
	}
	return doWithRetry(ctx, client, func() (*http.Request, error) {
		r, err := http.NewRequestWithContext(ctx, method, url, bytes.NewReader(raw))
		if err != nil {
			return nil, err
		}
		headers(r)
		return r, nil
	})
}

func postStream(ctx context.Context, client *http.Client, url string, headers func(*http.Request), body any) (*http.Response, error) {
	return send(ctx, client, url, func(r *http.Request) {
		headers(r)
		r.Header.Set("Accept", "text/event-stream")
	}, body)
}

const maxJSON = 32 << 20

func askJSON(ctx context.Context, client *http.Client, url string, headers func(*http.Request), body, out any) error {
	resp, err := send(ctx, client, url, headers, body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return json.NewDecoder(io.LimitReader(resp.Body, maxJSON)).Decode(out)
}

type answer interface {
	handle(data string) (done bool, err error)
	whole() bool
	response() ChatResponse
}

var errBroken = fmt.Errorf("the answer of the provider broke off: %w", io.ErrUnexpectedEOF)

func readAnswer(ctx context.Context, resp *http.Response, a answer) (ChatResponse, error) {
	defer resp.Body.Close()
	err := readEvents(resp.Body, a.handle)
	switch {
	case err != nil && ctx.Err() != nil:
		err = ctx.Err()
	case err == nil && !a.whole():
		err = errBroken
	}
	return a.response(), err
}

func readEvents(r io.Reader, handle func(data string) (done bool, err error)) error {
	br := bufio.NewReaderSize(r, 1<<16)
	var data []string
	for {
		line, err := br.ReadString('\n')
		if err != nil && err != io.EOF {
			return err
		}
		line = strings.TrimRight(line, "\r\n")
		if part, ok := strings.CutPrefix(line, "data:"); ok {
			data = append(data, strings.TrimPrefix(part, " "))
		}
		if line == "" || err == io.EOF {
			if all := strings.Join(data, "\n"); all != "" {
				if done, err := handle(all); done || err != nil {
					return err
				}
			}
			data = nil
		}
		if err == io.EOF {
			return nil
		}
	}
}
