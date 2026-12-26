package native

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
)

// OpenAI talks to OpenAI's Responses API: a model keeps its reasoning between
// the steps of a turn there, and newer models take tools only there. Nothing
// is stored at OpenAI (store: false); the reasoning comes back encrypted and
// goes along with the next request. A base URL or a model that does not know
// the API gets chat completions.
type OpenAI struct {
	OpenAICompat

	// What a model turned out not to take (its name is the key), for the life
	// of the client.
	chatOnly, noSummary sync.Map
}

// Chat implements Provider.
func (o *OpenAI) Chat(ctx context.Context, req ChatRequest, onEvent func(StreamEvent)) (ChatResponse, error) {
	if _, ok := o.chatOnly.Load(req.Model); ok {
		return o.OpenAICompat.Chat(ctx, req, onEvent)
	}
	ask := func(summary bool) (*http.Response, error) {
		return postStream(ctx, o.Client, o.base()+"/responses", o.headers, responsesRequest(req, summary))
	}
	_, without := o.noSummary.Load(req.Model)
	resp, err := ask(!without)
	if !without && refusesSummary(err) {
		o.noSummary.Store(req.Model, true)
		resp, err = ask(false)
	}
	if noResponsesAPI(err) {
		out, err := o.OpenAICompat.Chat(ctx, req, onEvent)
		if err == nil {
			o.chatOnly.Store(req.Model, true)
		}
		return out, err
	}
	if err != nil {
		return ChatResponse{}, err
	}
	return readAnswer(ctx, resp, &responsesStream{onEvent: onEvent})
}

// noResponsesAPI: the server has no such address, or the model is one that
// only chat completions serve.
func noResponsesAPI(err error) bool {
	var ae *APIError
	if !errors.As(err, &ae) {
		return false
	}
	switch ae.Status {
	case http.StatusNotFound, http.StatusMethodNotAllowed, http.StatusNotImplemented:
		return true
	case http.StatusBadRequest:
		return strings.Contains(ae.Message, "chat/completions")
	}
	return false
}

// refusesSummary: OpenAI gives summaries of the reasoning of some models only
// to verified organizations, and a few models have none.
func refusesSummary(err error) bool {
	var ae *APIError
	return errors.As(err, &ae) && ae.Status == http.StatusBadRequest && strings.Contains(strings.ToLower(ae.Message), "summar")
}

// openAIReasons says that a model of OpenAI reasons: the o models, and GPT
// from 5 on without the chat models.
func openAIReasons(id string) bool {
	if len(id) > 1 && id[0] == 'o' && id[1] >= '0' && id[1] <= '9' {
		return true
	}
	rest, ok := strings.CutPrefix(id, "gpt-")
	if !ok || strings.Contains(rest, "chat") {
		return false
	}
	digits := rest[:len(rest)-len(strings.TrimLeft(rest, "0123456789"))]
	n, _ := strconv.Atoi(digits)
	return n >= 5
}

// toResponses builds the input items. What came from this API goes back as it
// came (Part.Item); the rest of a history can be from anywhere.
func toResponses(msgs []Message) []any {
	var out []any
	for _, m := range msgs {
		if m.Role == "assistant" {
			var thoughts []any // sent only in front of what they led to
			add := func(item any) {
				out = append(append(out, thoughts...), item)
				thoughts = nil
			}
			for _, p := range m.Parts {
				switch {
				case p.Type == "thinking":
					if p.Item != nil {
						thoughts = append(thoughts, p.Item)
					}
				case p.Item != nil:
					add(p.Item)
				case p.Type == "text" && p.Text != "":
					add(map[string]any{"role": "assistant", "content": p.Text})
				case p.Type == "tool_use":
					add(map[string]any{"type": "function_call", "call_id": p.ToolID, "name": p.ToolName, "arguments": string(toolInput(string(p.Input)))})
				}
			}
			continue
		}
		var content []any
		for _, p := range m.Parts {
			switch p.Type {
			case "tool_result":
				text := p.Text
				if p.IsError {
					text = "Error: " + text
				}
				var output any = text
				if len(p.Images) > 0 {
					parts := []any{inputText(text)}
					for _, im := range p.Images {
						parts = append(parts, inputImage(im))
					}
					output = parts
				}
				out = append(out, map[string]any{"type": "function_call_output", "call_id": p.ToolID, "output": output})
			case "text":
				if p.Text != "" {
					content = append(content, inputText(p.Text))
				}
			case "image":
				content = append(content, inputImage(p))
			}
		}
		if len(content) > 0 {
			out = append(out, map[string]any{"role": "user", "content": content})
		}
	}
	return out
}

func inputText(s string) any { return map[string]any{"type": "input_text", "text": s} }

func inputImage(p Part) any {
	return map[string]any{"type": "input_image", "image_url": "data:" + p.MimeType + ";base64," + p.Data}
}

// rItem is an output item: a message, reasoning or a function call.
type rItem struct {
	Type    string `json:"type"`
	Content []struct {
		Text    string `json:"text"`
		Refusal string `json:"refusal"`
	} `json:"content"`
	Summary []struct {
		Text string `json:"text"`
	} `json:"summary"`
	CallID    string `json:"call_id"`
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type rRequest struct {
	Model        string      `json:"model"`
	Instructions string      `json:"instructions,omitempty"`
	Input        []any       `json:"input"`
	Tools        []rTool     `json:"tools,omitempty"`
	Reasoning    *rReasoning `json:"reasoning,omitempty"`
	Include      []string    `json:"include,omitempty"`
	MaxTokens    int         `json:"max_output_tokens,omitempty"`
	Stream       bool        `json:"stream"`
	Store        bool        `json:"store"`
}

type rTool struct {
	Type        string          `json:"type"`
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Schema      json.RawMessage `json:"parameters"`
	Strict      bool            `json:"strict"` // not said, the API rewrites the schemas
}

type rReasoning struct {
	Effort  string `json:"effort,omitempty"`
	Summary string `json:"summary,omitempty"`
}

func responsesRequest(req ChatRequest, summary bool) rRequest {
	out := rRequest{Model: req.Model, Instructions: req.System, Input: toResponses(req.Messages), MaxTokens: req.MaxTokens, Stream: true}
	for _, t := range req.Tools {
		out.Tools = append(out.Tools, rTool{Type: "function", Name: t.Name, Description: t.Description, Schema: t.Schema})
	}
	var reasoning rReasoning
	if req.Effort != "" {
		reasoning.Effort = clampEffort(req.Effort)
	}
	if openAIReasons(req.Model) {
		out.Include = []string{"reasoning.encrypted_content"}
		if summary {
			reasoning.Summary = "auto"
		}
	}
	if reasoning != (rReasoning{}) {
		out.Reasoning = &reasoning
	}
	return out
}

// responsesStream puts an answer together from its events.
type responsesStream struct {
	onEvent func(StreamEvent)
	parts   []Part
	open    string // text of the message that is being written
	// Two messages of one answer (a word on what comes next, then the answer)
	// and two parts of a summary are paragraphs.
	texts, thoughts int
	usage           ChatUsage
	stop            string
	ended           bool
}

type rEvent struct {
	Type     string          `json:"type"`
	Delta    string          `json:"delta"`
	Item     json.RawMessage `json:"item"`
	Response struct {
		Error      *wireError `json:"error"`
		Incomplete struct {
			Reason string `json:"reason"`
		} `json:"incomplete_details"`
		Usage struct {
			InputTokens  int `json:"input_tokens"`
			OutputTokens int `json:"output_tokens"`
			Details      struct {
				Cached int `json:"cached_tokens"`
				Writes int `json:"cache_write_tokens"`
			} `json:"input_tokens_details"`
		} `json:"usage"`
	} `json:"response"`
	// An error event has its fields at the top or in "error".
	Error   *wireError `json:"error"`
	Code    any        `json:"code"`
	Message string     `json:"message"`
}

func (s *responsesStream) handle(data string) (done bool, err error) {
	var e rEvent
	if json.Unmarshal([]byte(data), &e) != nil {
		return false, errBroken
	}
	switch e.Type {
	case "response.output_text.delta", "response.refusal.delta":
		if s.open == "" {
			s.texts++
			e.Delta = gap(s.texts) + e.Delta
		}
		s.open += e.Delta
		s.say("text", e.Delta)
	case "response.reasoning_summary_part.added":
		s.thoughts++
		s.say("thinking", gap(s.thoughts))
	case "response.reasoning_summary_text.delta":
		s.say("thinking", e.Delta)
	case "response.output_item.done":
		if p, ok := partOf(e.Item, s.open); ok {
			s.parts = append(s.parts, p)
		}
		s.open = ""
	case "response.completed", "response.incomplete", "response.failed":
		s.ended = e.Type != "response.failed"
		u := e.Response.Usage
		s.usage = ChatUsage{InputTokens: u.InputTokens, OutputTokens: u.OutputTokens, CacheReadTokens: u.Details.Cached, CacheWriteTokens: u.Details.Writes}
		switch {
		case e.Type == "response.failed":
			return true, cmp.Or(e.Response.Error, &wireError{Message: "The provider gave up on the answer."}).inStream()
		case e.Type == "response.completed":
		case e.Response.Incomplete.Reason == "content_filter":
			s.stop = "refusal"
		default:
			s.stop = "max_tokens"
		}
		return true, nil
	case "error", "": // a server that is not OpenAI's can leave the type out
		if e.Type == "error" || e.Error != nil {
			return true, cmp.Or(e.Error, &wireError{Code: e.Code, Message: e.Message}).inStream()
		}
	}
	return false, nil
}

func (s *responsesStream) say(kind, text string) {
	if s.onEvent != nil && text != "" {
		s.onEvent(StreamEvent{Type: kind, Text: text})
	}
}

// gap stands before the n-th text.
func gap(n int) string {
	if n > 1 {
		return "\n\n"
	}
	return ""
}

func (s *responsesStream) whole() bool { return s.ended }

func (s *responsesStream) response() ChatResponse {
	out := ChatResponse{Message: Message{Role: "assistant", Parts: s.parts}, StopReason: s.stop, Usage: s.usage}
	if s.open != "" { // broken off in the middle
		out.Message.Parts = append(out.Message.Parts, Part{Type: "text", Text: s.open})
	}
	if s.stop == "" && s.ended {
		out.StopReason = "end_turn"
		if len(out.Message.ToolUses()) > 0 {
			out.StopReason = "tool_use"
		}
	}
	return out
}

// partOf is a finished output item as a part. text is what was streamed.
func partOf(raw json.RawMessage, text string) (Part, bool) {
	var it rItem
	if json.Unmarshal(raw, &it) != nil {
		return Part{}, false
	}
	switch it.Type {
	case "message":
		if text == "" {
			for _, c := range it.Content {
				text += c.Text + c.Refusal
			}
		}
		return Part{Type: "text", Text: text, Item: raw}, text != ""
	case "reasoning":
		var ts []string
		for _, s := range it.Summary {
			ts = append(ts, s.Text)
		}
		return Part{Type: "thinking", Text: strings.Join(ts, "\n\n"), Item: raw}, true
	case "function_call":
		return Part{Type: "tool_use", ToolID: it.CallID, ToolName: it.Name, Input: toolInput(it.Arguments), Item: raw}, true
	}
	return Part{}, false
}
