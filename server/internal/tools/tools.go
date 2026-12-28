package tools

import (
	"context"
	"encoding/json"

	"acorn/internal/domain"
)

type Annotations struct {
	Title           string `json:"title,omitempty"`
	ReadOnlyHint    *bool  `json:"readOnlyHint,omitempty"`
	DestructiveHint *bool  `json:"destructiveHint,omitempty"`
	IdempotentHint  *bool  `json:"idempotentHint,omitempty"`
	OpenWorldHint   *bool  `json:"openWorldHint,omitempty"`
}

type Tool struct {
	Name        string
	Description string
	InputSchema json.RawMessage
	Title       string
	Class       domain.ToolClass
	Answer      Answer
	Kind        string
	Always      bool
	Handler     func(ctx context.Context, call Call) (Result, error)
}

type Answer string

const (
	Clean         Answer = "clean"
	HandledByTool Answer = "handled_by_tool"
	Kept          Answer = "kept"
	Others        Answer = "others"
	OthersNow     Answer = "others_now"
)

func (a Answer) Cleaned() bool { return a != Clean && a != HandledByTool && a != OthersNow }

func (a Answer) Marked() bool { return a != Clean && a != HandledByTool && a != Kept }

func Bind(t Tool) Tool {
	inner := t.Handler
	t.Handler = func(ctx context.Context, call Call) (Result, error) {
		call.Tool = t
		return inner(ctx, call)
	}
	return t
}

type Call struct {
	Tool Tool
	domain.Session
	TurnID string
	Args   json.RawMessage
}

type callKey struct{}

func WithCall(ctx context.Context, c Call) context.Context {
	return context.WithValue(ctx, callKey{}, c)
}

func CallOf(ctx context.Context) Call {
	c, _ := ctx.Value(callKey{}).(Call)
	return c
}

type Content struct {
	Type     string `json:"type"`
	Text     string `json:"text,omitempty"`
	MimeType string `json:"mimeType,omitempty"`
	Data     string `json:"data,omitempty"`
}

type Result struct {
	Content []Content
	IsError bool
}

func Text(s string) Result { return Result{Content: []Content{{Type: "text", Text: s}}} }

func Error(s string) Result {
	return Result{Content: []Content{{Type: "text", Text: s}}, IsError: true}
}

type Provider interface {
	ToolsFor(ctx context.Context, botID string) ([]Tool, error)
}
