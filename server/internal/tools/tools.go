// Package tools is the shared shape of an Acorn tool. The Acorn tool set
// (memory, bots, routines, computer, ...) is written against it, and the MCP
// layer serves any []Tool as an MCP server.
package tools

import (
	"context"
	"encoding/json"

	"acorn/internal/domain"
)

// Annotations are what the server of a connection says about one of its tools.
type Annotations struct {
	Title           string `json:"title,omitempty"`
	ReadOnlyHint    *bool  `json:"readOnlyHint,omitempty"`
	DestructiveHint *bool  `json:"destructiveHint,omitempty"`
	IdempotentHint  *bool  `json:"idempotentHint,omitempty"`
	OpenWorldHint   *bool  `json:"openWorldHint,omitempty"`
}

// Tool is one callable tool.
type Tool struct {
	Name        string
	Description string
	// InputSchema is a JSON Schema object for the arguments.
	InputSchema json.RawMessage
	// Title is what a person reads instead of the name.
	Title string
	// Class says what the tool can do; the approvals read it.
	Class domain.ToolClass
	// Answer says whose words the tool gives back.
	Answer Answer
	// Kind groups the tool for approvals ("computer", "mail"; "" = Acorn itself).
	Kind string
	// Always asks the agent to show the tool from the start, and not only
	// after a search for tools: one that is not in sight is not thought of.
	Always  bool
	Handler func(ctx context.Context, call Call) (Result, error)
}

// Answer is whose words can stand in the answers of a tool. Two things depend
// on it: what the user told the bot to forget is taken out, and a text of
// others is marked, so that Acorn knows that the bot has read it. The zero
// value gets both.
type Answer string

const (
	// Clean are Acorn's own words, those that the bot has just written, or an
	// answer whose tool looks after both itself, text by text.
	Clean Answer = "clean"
	// Kept is what was written before, by the user, a bot or others. What is
	// forgotten is taken out. When there is a text of others in it, the tool
	// marks that part.
	Kept Answer = "kept"
	// Others is text of other people.
	Others Answer = "others"
	// OthersNow is text of other people that stays as it is: the tool shows how
	// things stand now, or has taken out what is forgotten.
	OthersNow Answer = "others_now"
)

// Cleaned reports whether what is forgotten has to be taken out.
func (a Answer) Cleaned() bool { return a != Clean && a != OthersNow }

// Marked reports whether the answer has to be marked as text of others.
func (a Answer) Marked() bool { return a != Clean && a != Kept }

// Bind lets the handler of a tool know its tool (Call.Tool).
func Bind(t Tool) Tool {
	inner := t.Handler
	t.Handler = func(ctx context.Context, call Call) (Result, error) {
		call.Tool = t
		return inner(ctx, call)
	}
	return t
}

// Call is one invocation.
type Call struct {
	// Tool is the tool that is called (Bind).
	Tool Tool
	// Session is the session of the bot that calls. Its group, task or side
	// chat can be gone, or no longer the bot's: a tool checks that before it
	// uses it (engine.PlaceOfCall).
	domain.Session
	// TurnID is the engine turn that made the call, when known.
	TurnID string
	Args   json.RawMessage
}

type callKey struct{}

// WithCall lets the tool list and what a tool starts know the call they came
// from. For a list, only the bot and the session are set.
func WithCall(ctx context.Context, c Call) context.Context {
	return context.WithValue(ctx, callKey{}, c)
}

// CallOf returns the call that WithCall put into ctx, or an empty one when
// no tool call is behind ctx.
func CallOf(ctx context.Context) Call {
	c, _ := ctx.Value(callKey{}).(Call)
	return c
}

// Content is one part of a tool result (MCP content block).
type Content struct {
	Type     string `json:"type"` // "text" | "image"
	Text     string `json:"text,omitempty"`
	MimeType string `json:"mimeType,omitempty"`
	Data     string `json:"data,omitempty"` // base64
}

// Result is what a tool returns.
type Result struct {
	Content []Content
	IsError bool
}

// Text is a helper for a plain text result.
func Text(s string) Result { return Result{Content: []Content{{Type: "text", Text: s}}} }

// Error is a helper for an error result the model can read and act on.
func Error(s string) Result {
	return Result{Content: []Content{{Type: "text", Text: s}}, IsError: true}
}

// Provider returns the tools for one bot (the set depends on permissions).
type Provider interface {
	ToolsFor(ctx context.Context, botID string) ([]Tool, error)
}
