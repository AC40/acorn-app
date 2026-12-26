package domain

import (
	"encoding/json"
	"slices"
	"strings"
	"time"

	"acorn/internal/runtime"
)

// ItemStatus says how far an item is.
type ItemStatus string

const (
	ItemQueued    ItemStatus = "queued"
	ItemStreaming ItemStatus = "streaming"
	ItemDone      ItemStatus = "done"
	ItemError     ItemStatus = "error"
	ItemCancelled ItemStatus = "cancelled"
)

// ItemKind says what an item of a chat is, and with it what its Data holds.
type ItemKind string

const (
	KindUserMessage      ItemKind = "user_message"
	KindAssistantMessage ItemKind = "assistant_message"
	KindThinking         ItemKind = "thinking"
	KindToolCall         ItemKind = "tool_call"
	KindApproval         ItemKind = "approval"
	KindPlan             ItemKind = "plan"
	KindBotMessage       ItemKind = "bot_message"
	KindRoutineRun       ItemKind = "routine_run"
	KindHandoff          ItemKind = "handoff"
	KindCompaction       ItemKind = "compaction"
	KindSystem           ItemKind = "system"
	KindError            ItemKind = "error"
	KindTurnSummary      ItemKind = "turn_summary"
	// KindFiles is a bot sending files into the thread (attach_file).
	KindFiles ItemKind = "files"
	// KindPage is a card for a page a bot created or changed in a turn.
	KindPage ItemKind = "page"
	// KindSignIn asks the user to sign in to a connection again.
	KindSignIn ItemKind = "sign_in"
	// KindRoutineNotice says that a routine missed runs, was paused by the
	// server or came to its end.
	KindRoutineNotice ItemKind = "routine_notice"
	// KindRoutineSuggestion is a routine a bot proposes (Add, Edit, No thanks).
	KindRoutineSuggestion ItemKind = "routine_suggestion"
	// KindTasks is the card of a batch in the chat that started it.
	KindTasks ItemKind = "tasks"
	// KindTaskResults marks the turn in which a bot reads the results of a batch.
	KindTaskResults ItemKind = "task_results"
	// KindMeeting is the card of a meeting in the bot's chat.
	KindMeeting ItemKind = "meeting"
)

// Item is one entry of a thread.
type Item struct {
	ID        string          `json:"id"`
	ThreadID  string          `json:"threadId"`
	Seq       int64           `json:"seq"`
	TurnID    *string         `json:"turnId"`
	Kind      ItemKind        `json:"kind"`
	Author    Author          `json:"author"`
	CreatedAt time.Time       `json:"createdAt"`
	UpdatedAt time.Time       `json:"updatedAt"`
	Status    ItemStatus      `json:"status"`
	Text      *string         `json:"text"`
	Data      json.RawMessage `json:"data"`
	// Reactions are the emoji the user and bots put on the item, oldest
	// first. Left out when there are none.
	Reactions []Reaction `json:"reactions,omitempty"`
}

// Reaction is one emoji on an item by the user or a bot.
type Reaction struct {
	Emoji     string    `json:"emoji"`
	Author    Author    `json:"author"`
	CreatedAt time.Time `json:"createdAt"`
}

// SearchHit is one item found by message search.
type SearchHit struct {
	BotID    string   `json:"botId"`
	ThreadID string   `json:"threadId"`
	ItemID   string   `json:"itemId"`
	Seq      int64    `json:"seq"`
	Kind     ItemKind `json:"kind"`
	Author   Author   `json:"author"`
	// Snippet is the part of the text around the match, on one line; Ranges
	// mark the matched words in it (UTF-16 code units).
	Snippet   string      `json:"snippet"`
	Ranges    []TextRange `json:"ranges"`
	CreatedAt time.Time   `json:"createdAt"`
	// GroupID and GroupName are set for an item of a group's thread.
	GroupID   *string `json:"groupId,omitempty"`
	GroupName *string `json:"groupName,omitempty"`
}

// TextRange is a part of a text in UTF-16 code units.
type TextRange struct {
	Start  int `json:"start"`
	Length int `json:"length"`
}

// ReplyRef is the message a user message answers (UserMessageData.ReplyTo).
type ReplyRef struct {
	ItemID string `json:"itemId"`
	Seq    int64  `json:"seq"`
	Author Author `json:"author"`
	// Excerpt is the start of the quoted message (at most ~200 characters).
	Excerpt string `json:"excerpt"`
	// Quote is the part of the message the user selected, with its line
	// breaks. Empty when the reply is to the whole message; Excerpt is
	// then the start of the message, else the start of this part.
	Quote string `json:"quote,omitempty"`
}

// Author types.
const (
	AuthorUser    = "user"
	AuthorBot     = "bot"
	AuthorSystem  = "system"
	AuthorRoutine = "routine"
)

// Author says who wrote an item.
type Author struct {
	Type string  `json:"type"`
	ID   *string `json:"id"`
	Name *string `json:"name"`
}

// UserMessageData is Item.Data for user_message.
type UserMessageData struct {
	Attachments []AttachmentRef `json:"attachments"`
	Voice       bool            `json:"voice"`
	ClientID    *string         `json:"clientId"`
	// Mentions are the chips the user put in the message (@ and $ in the
	// composer). Left out when there are none.
	Mentions []Mention `json:"mentions,omitempty"`
	// ReplyTo is the message this one answers. Left out when none.
	ReplyTo *ReplyRef `json:"replyTo,omitempty"`
	// Quotes are passages the user quoted, each with a comment. Left out
	// when none.
	Quotes []Quote `json:"quotes,omitempty"`
	// Steered marks a message the user gave to a running turn (it did not
	// start a turn of its own). Left out otherwise.
	Steered bool `json:"steered,omitempty"`
	// Edited is when the user last changed the message while it waited.
	Edited *time.Time `json:"editedAt,omitempty"`
	// Source says where the message came from when it did not come from an
	// Acorn app (a Telegram chat, an email). Left out for app messages.
	Source *MessageSource `json:"source,omitempty"`
	// Call is the voice call the message was spoken in. Left out otherwise.
	Call string `json:"call,omitempty"`
	// Prepared: the user pressed a button and Acorn wrote the text ("Ask
	// again", an action from a call). Its words are not theirs for the safety
	// check. Others names whose words it holds, when it is not only Acorn's.
	Prepared bool   `json:"prepared,omitempty"`
	Others   string `json:"others,omitempty"`
}

// CallLineData is the data of an assistant message the bot spoke in a voice
// call. The text is what the user heard; Interrupted: the user cut in there.
type CallLineData struct {
	Voice       bool   `json:"voice"`
	Call        string `json:"call"`
	Interrupted bool   `json:"interrupted,omitempty"`
}

// ChannelKind is a way into Acorn from outside of its apps.
type ChannelKind string

const (
	SourceTelegram ChannelKind = "telegram"
	SourceEmail    ChannelKind = "email"
	SourceSlack    ChannelKind = "slack"
)

// MessageSource is the channel a user message came in through.
type MessageSource struct {
	Kind      ChannelKind `json:"kind"`
	ChannelID string      `json:"channelId"`
	// Ref is the channel's own address of the conversation: the Telegram
	// chat id; for Slack the channel and the message; for email the mail's
	// id at the provider.
	Ref string `json:"ref,omitempty"`
	// From is the sender as shown ("Sam (@sam)", "Bob <bob@example.com>").
	From string `json:"from,omitempty"`
	// Email only.
	FromAddress string     `json:"fromAddress,omitempty"`
	To          string     `json:"to,omitempty"`
	Cc          string     `json:"cc,omitempty"`
	Subject     string     `json:"subject,omitempty"`
	Date        *time.Time `json:"date,omitempty"`
	MessageID   string     `json:"messageId,omitempty"` // RFC 5322 Message-ID
	// FromUser is true when the sender is the mailbox owner.
	FromUser bool `json:"fromUser,omitempty"`
}

// Chat reports whether the user wrote the message in a messenger.
func (m *MessageSource) Chat() bool { return m.Kind == SourceTelegram || m.Kind == SourceSlack }

// Mention kinds.
const (
	MentionBot        = "bot"
	MentionFile       = "file"
	MentionRoutine    = "routine"
	MentionSkill      = "skill"
	MentionConnection = "connection"
)

// Mention is a structured reference in a user message. ID depends on Kind:
// a bot id or handle, a file "shared:/path" or "bot:<id>:/path", a routine
// id, a skill name, a connection id.
type Mention struct {
	Kind  string `json:"kind"`
	ID    string `json:"id"`
	Label string `json:"label"`
}

// ToolCallData is Item.Data for tool_call.
type ToolCallData struct {
	ToolCallID string             `json:"toolCallId"`
	Title      string             `json:"title"`
	Kind       string             `json:"kind"`
	Status     string             `json:"status"`
	Input      json.RawMessage    `json:"input"`
	Output     *string            `json:"output"`
	Locations  []runtime.Location `json:"locations"`
	Server     *string            `json:"server"`
	Tool       *string            `json:"tool"`
	Diff       *runtime.Diff      `json:"diff"`
	// Agent is set for a subagent of the brain.
	Agent *runtime.Subagent `json:"agent,omitempty"`
	// StartedAt is when it began to run (after an approval), EndedAt when it
	// was over.
	StartedAt *time.Time `json:"startedAt,omitempty"`
	EndedAt   *time.Time `json:"endedAt,omitempty"`
	// CanStop: it runs, and POST /api/items/{id}/stop can end it alone.
	CanStop bool `json:"canStop,omitempty"`
	// Stopped: the user ended it.
	Stopped bool `json:"stopped,omitempty"`
	// Checked is why the safety check let it pass ("" = it did not look).
	Checked string `json:"checked,omitempty"`
}

// Ended reports whether the call is over.
func (d ToolCallData) Ended() bool { return d.Status == "completed" || d.Status == "failed" }

// Subject is the command, the address or the path that a call is about, for
// the rules and the safety check.
func (d ToolCallData) Subject() string {
	var m map[string]any
	if len(d.Input) > 0 && json.Unmarshal(d.Input, &m) == nil {
		for _, k := range []string{"command", "cmd", "url", "path", "file_path", "filePath", "target"} {
			switch v := m[k].(type) {
			case string:
				if v != "" {
					return v
				}
			case []any:
				parts := make([]string, 0, len(v))
				for _, p := range v {
					if s, ok := p.(string); ok {
						parts = append(parts, s)
					}
				}
				if len(parts) > 0 {
					return strings.Join(parts, " ")
				}
			}
		}
	}
	var paths []string // one edit can change several files
	for _, l := range d.Locations {
		if !slices.Contains(paths, l.Path) {
			paths = append(paths, l.Path)
		}
	}
	return strings.Join(paths, "\n")
}

// PlanData is Item.Data for plan.
type PlanData struct {
	Entries []runtime.PlanEntry `json:"entries"`
}

// BotMessageData is Item.Data for bot_message.
type BotMessageData struct {
	FromBotID     string  `json:"fromBotId"`
	ToBotID       string  `json:"toBotId"`
	Direction     string  `json:"direction"` // in | out
	ExpectsReply  bool    `json:"expectsReply"`
	ReplyToItemID *string `json:"replyToItemId"`
	// PeerItemID is the matching item in the other bot's thread.
	PeerItemID *string `json:"peerItemId"`
	// Behind lists more bots that read what the sender gets back: the other
	// members of its group, or the bot that asked the sender.
	Behind []string `json:"behind,omitempty"`
}

// RoutineRunData is Item.Data for routine_run.
type RoutineRunData struct {
	RoutineID    string    `json:"routineId"`
	RoutineName  string    `json:"routineName"`
	ScheduledFor time.Time `json:"scheduledFor"`
	RunID        string    `json:"runId,omitempty"`
	// Trigger and Detail as in RoutineRun; Context is the webhook request
	// or the change the run was given.
	Trigger TriggerType `json:"trigger,omitempty"`
	Detail  *string     `json:"detail,omitempty"`
	Context *string     `json:"context,omitempty"`
	// Beside: the run has a session of its own next to the chat.
	Beside bool `json:"beside,omitempty"`
}

// Handoff modes.
const (
	HandoffNative     = "native"
	HandoffSummary    = "summary"
	HandoffTranscript = "transcript"
	// A brain that stands in for another one takes over, and gives back.
	HandoffFallback    = "fallback"
	HandoffFallbackEnd = "fallback_end"
)

// HandoffData is Item.Data for handoff.
type HandoffData struct {
	FromBrain Brain  `json:"fromBrain"`
	ToBrain   Brain  `json:"toBrain"`
	Mode      string `json:"mode"`
	// For a fallback: why, until when (when known), and whether the brain
	// that takes over is paid per use.
	Cause string     `json:"cause,omitempty"`
	Until *time.Time `json:"until,omitempty"`
	Paid  bool       `json:"paid,omitempty"`
}

// CompactionData is Item.Data for compaction.
type CompactionData struct {
	Reason string `json:"reason"` // switch | context_limit | manual
	// Before and After are the size of the session in tokens (0 = not known).
	Before int `json:"before,omitempty"`
	After  int `json:"after,omitempty"`
	// Error is why it did not work (the item's status is then "error").
	Error string `json:"error,omitempty"`
}

// SystemData is Item.Data for system.
type SystemData struct {
	Level string  `json:"level"`
	Code  *string `json:"code"`
}

// ErrorData is Item.Data for error.
type ErrorData struct {
	Code string `json:"code"`
	Hint string `json:"hint"`
	// Recovery says what can be done about it. Left out for errors that
	// belong to no turn.
	Recovery *Recovery `json:"recovery,omitempty"`
}

// TurnSummaryData is Item.Data for turn_summary.
type TurnSummaryData struct {
	DurationMs int64       `json:"durationMs"`
	ToolCalls  int         `json:"toolCalls"`
	Brain      Brain       `json:"brain"`
	Usage      *UsageTotal `json:"usage"`
}

// UsageTotal is token use of a turn.
type UsageTotal struct {
	InputTokens  int `json:"inputTokens"`
	OutputTokens int `json:"outputTokens"`
}

// AttachmentRef points at an uploaded file.
type AttachmentRef struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	MimeType string `json:"mimeType"`
	Size     int64  `json:"size"`
	URL      string `json:"url"`
}

// FileSource says where a file sent into the thread came from.
type FileSource struct {
	Root string `json:"root"` // "bot:<id>" or "shared", as in the files API
	Path string `json:"path"`
}

// SentFile is a file a bot sent into the thread: a copy taken when it was
// sent (later changes to the original do not change it).
type SentFile struct {
	AttachmentRef
	Source FileSource `json:"source"`
}

// FilesData is the data of a files item.
type FilesData struct {
	Files []SentFile `json:"files"`
}
