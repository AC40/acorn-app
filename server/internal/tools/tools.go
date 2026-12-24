// Package tools is the shared shape of an Acorn tool. The Acorn tool set
// (memory, bots, routines, computer, ...) is written against it, and the MCP
// layer serves any []Tool as an MCP server.
package tools

import (
	"context"
	"encoding/json"
)

// Annotations follow MCP tool annotations.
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
	Annotations Annotations
	// Kind groups the tool for approvals: "acorn" or "computer".
	Kind string
	// Always asks the agent to show the tool from the start, and not only
	// after a search for tools: one that is not in sight is not thought of.
	Always  bool
	Handler func(ctx context.Context, call Call) (Result, error)
}

// Call is one invocation.
type Call struct {
	BotID string
	// TurnID is the engine turn that made the call, when known.
	TurnID string
	// GroupID is set when the call comes from the bot's session in a group
	// chat (the X-Acorn-Group header). Tools must check that the bot is a
	// member before they use it.
	GroupID string
	// RoutineID is set when the call comes from a routine run that works
	// beside the chat (the X-Acorn-Routine header).
	RoutineID string
	// SideID is set when the call comes from a side chat (the X-Acorn-Side
	// header). Tools must check that it belongs to the bot.
	SideID string
	// TaskID is set when the call comes from the session of a background
	// task (the X-Acorn-Task header). Tools must check that the bot works on
	// that task before they use it.
	TaskID string
	Args   json.RawMessage
}

// RoutineHeader carries the routine id on the MCP requests of a session
// that runs a routine beside the chat, so that its tools act for that run
// and not for the chat's turn.
const RoutineHeader = "X-Acorn-Routine"

// SessionOf is the engine's key of the session that made a call: the bot's
// chat (bot), or a routine run beside it (bot@routine:<id>).
func SessionOf(botID, routineID string) string {
	if routineID == "" {
		return botID
	}
	return botID + "@" + RoutineSession + routineID
}

// RoutineSession starts the second part of a key of SessionOf. Keys follow
// the pattern of group sessions (bot@group); the prefix tells them apart.
const RoutineSession = "routine:"

type routineKey struct{}

// WithRoutine marks ctx as a call of a routine's own session ("" = no mark).
func WithRoutine(ctx context.Context, routineID string) context.Context {
	if routineID == "" {
		return ctx
	}
	return context.WithValue(ctx, routineKey{}, routineID)
}

// RoutineOf returns the routine whose own session made the call ("" = none).
func RoutineOf(ctx context.Context) string {
	id, _ := ctx.Value(routineKey{}).(string)
	return id
}

type callKey struct{}

// WithCall lets what a tool starts know the call it came from.
func WithCall(ctx context.Context, c Call) context.Context {
	return context.WithValue(ctx, callKey{}, c)
}

// CallOf returns the call that WithCall put into ctx.
func CallOf(ctx context.Context) (Call, bool) {
	c, ok := ctx.Value(callKey{}).(Call)
	return c, ok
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

// Errorf is a helper for an error result the model can read and act on.
func Error(s string) Result {
	return Result{Content: []Content{{Type: "text", Text: s}}, IsError: true}
}

// Provider returns the tools for one bot (the set depends on permissions).
type Provider interface {
	ToolsFor(ctx context.Context, botID string) ([]Tool, error)
}

// RoutineMarks is the name under which a routine keeps what the session had
// read that wrote its prompt: each run of it starts with that.
func RoutineMarks(routineID string) string { return "routine:" + routineID }
