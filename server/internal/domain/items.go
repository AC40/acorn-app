package domain

import (
	"encoding/json"
	"slices"
	"strings"
	"time"

	"acorn/internal/runtime"
)

type ItemStatus string

const (
	ItemQueued    ItemStatus = "queued"
	ItemStreaming ItemStatus = "streaming"
	ItemDone      ItemStatus = "done"
	ItemError     ItemStatus = "error"
	ItemCancelled ItemStatus = "cancelled"
)

type ItemKind string

const (
	KindUserMessage       ItemKind = "user_message"
	KindAssistantMessage  ItemKind = "assistant_message"
	KindThinking          ItemKind = "thinking"
	KindToolCall          ItemKind = "tool_call"
	KindApproval          ItemKind = "approval"
	KindPlan              ItemKind = "plan"
	KindBotMessage        ItemKind = "bot_message"
	KindRoutineRun        ItemKind = "routine_run"
	KindHandoff           ItemKind = "handoff"
	KindCompaction        ItemKind = "compaction"
	KindSystem            ItemKind = "system"
	KindError             ItemKind = "error"
	KindTurnSummary       ItemKind = "turn_summary"
	KindFiles             ItemKind = "files"
	KindPage              ItemKind = "page"
	KindSignIn            ItemKind = "sign_in"
	KindRoutineNotice     ItemKind = "routine_notice"
	KindRoutineSuggestion ItemKind = "routine_suggestion"
	KindTasks             ItemKind = "tasks"
	KindTaskResults       ItemKind = "task_results"
	KindMeeting           ItemKind = "meeting"
)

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
	Reactions []Reaction      `json:"reactions,omitempty"`
}

type Reaction struct {
	Emoji     string    `json:"emoji"`
	Author    Author    `json:"author"`
	CreatedAt time.Time `json:"createdAt"`
}

type SearchHit struct {
	BotID     string      `json:"botId"`
	ThreadID  string      `json:"threadId"`
	ItemID    string      `json:"itemId"`
	Seq       int64       `json:"seq"`
	Kind      ItemKind    `json:"kind"`
	Author    Author      `json:"author"`
	Snippet   string      `json:"snippet"`
	Ranges    []TextRange `json:"ranges"`
	CreatedAt time.Time   `json:"createdAt"`
	GroupID   *string     `json:"groupId,omitempty"`
	GroupName *string     `json:"groupName,omitempty"`
}

type TextRange struct {
	Start  int `json:"start"`
	Length int `json:"length"`
}

type ReplyRef struct {
	ItemID  string `json:"itemId"`
	Seq     int64  `json:"seq"`
	Author  Author `json:"author"`
	Excerpt string `json:"excerpt"`
	Quote   string `json:"quote,omitempty"`
}

const (
	AuthorUser    = "user"
	AuthorBot     = "bot"
	AuthorSystem  = "system"
	AuthorRoutine = "routine"
)

type Author struct {
	Type string  `json:"type"`
	ID   *string `json:"id"`
	Name *string `json:"name"`
}

type UserMessageData struct {
	Attachments []AttachmentRef `json:"attachments"`
	Voice       bool            `json:"voice"`
	ClientID    *string         `json:"clientId"`
	Mentions    []Mention       `json:"mentions,omitempty"`
	ReplyTo     *ReplyRef       `json:"replyTo,omitempty"`
	Quotes      []Quote         `json:"quotes,omitempty"`
	Steered     bool            `json:"steered,omitempty"`
	Edited      *time.Time      `json:"editedAt,omitempty"`
	Source      *MessageSource  `json:"source,omitempty"`
	Call        string          `json:"call,omitempty"`
	Prepared    bool            `json:"prepared,omitempty"`
	Others      string          `json:"others,omitempty"`
}

type CallLineData struct {
	Voice       bool   `json:"voice"`
	Call        string `json:"call"`
	Interrupted bool   `json:"interrupted,omitempty"`
}

type ChannelKind string

const (
	SourceTelegram ChannelKind = "telegram"
	SourceEmail    ChannelKind = "email"
	SourceSlack    ChannelKind = "slack"
)

type MessageSource struct {
	Kind        ChannelKind `json:"kind"`
	ChannelID   string      `json:"channelId"`
	Ref         string      `json:"ref,omitempty"`
	From        string      `json:"from,omitempty"`
	FromAddress string      `json:"fromAddress,omitempty"`
	To          string      `json:"to,omitempty"`
	Cc          string      `json:"cc,omitempty"`
	Subject     string      `json:"subject,omitempty"`
	Date        *time.Time  `json:"date,omitempty"`
	MessageID   string      `json:"messageId,omitempty"`
	FromUser    bool        `json:"fromUser,omitempty"`
}

func (m *MessageSource) Chat() bool { return m.Kind == SourceTelegram || m.Kind == SourceSlack }

const (
	MentionBot        = "bot"
	MentionFile       = "file"
	MentionRoutine    = "routine"
	MentionSkill      = "skill"
	MentionConnection = "connection"
)

type Mention struct {
	Kind  string `json:"kind"`
	ID    string `json:"id"`
	Label string `json:"label"`
}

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
	Agent      *runtime.Subagent  `json:"agent,omitempty"`
	StartedAt  *time.Time         `json:"startedAt,omitempty"`
	EndedAt    *time.Time         `json:"endedAt,omitempty"`
	CanStop    bool               `json:"canStop,omitempty"`
	Stopped    bool               `json:"stopped,omitempty"`
	Checked    string             `json:"checked,omitempty"`
}

func (d ToolCallData) Ended() bool { return d.Status == "completed" || d.Status == "failed" }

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
	var paths []string
	for _, l := range d.Locations {
		if !slices.Contains(paths, l.Path) {
			paths = append(paths, l.Path)
		}
	}
	return strings.Join(paths, "\n")
}

type PlanData struct {
	Entries []runtime.PlanEntry `json:"entries"`
}

type BotMessageData struct {
	FromBotID     string   `json:"fromBotId"`
	ToBotID       string   `json:"toBotId"`
	Direction     string   `json:"direction"`
	ExpectsReply  bool     `json:"expectsReply"`
	ReplyToItemID *string  `json:"replyToItemId"`
	PeerItemID    *string  `json:"peerItemId"`
	Behind        []string `json:"behind,omitempty"`
}

type RoutineRunData struct {
	RoutineID    string      `json:"routineId"`
	RoutineName  string      `json:"routineName"`
	ScheduledFor time.Time   `json:"scheduledFor"`
	RunID        string      `json:"runId,omitempty"`
	Trigger      TriggerType `json:"trigger,omitempty"`
	Detail       *string     `json:"detail,omitempty"`
	Context      *string     `json:"context,omitempty"`
	Beside       bool        `json:"beside,omitempty"`
}

const (
	HandoffNative      = "native"
	HandoffSummary     = "summary"
	HandoffTranscript  = "transcript"
	HandoffFallback    = "fallback"
	HandoffFallbackEnd = "fallback_end"
)

type HandoffData struct {
	FromBrain Brain      `json:"fromBrain"`
	ToBrain   Brain      `json:"toBrain"`
	Mode      string     `json:"mode"`
	Cause     string     `json:"cause,omitempty"`
	Until     *time.Time `json:"until,omitempty"`
	Paid      bool       `json:"paid,omitempty"`
}

type CompactionData struct {
	Reason string `json:"reason"`
	Before int    `json:"before,omitempty"`
	After  int    `json:"after,omitempty"`
	Error  string `json:"error,omitempty"`
}

type SystemData struct {
	Level string  `json:"level"`
	Code  *string `json:"code"`
}

type ErrorData struct {
	Code     string    `json:"code"`
	Hint     string    `json:"hint"`
	Recovery *Recovery `json:"recovery,omitempty"`
}

type TurnSummaryData struct {
	DurationMs int64       `json:"durationMs"`
	ToolCalls  int         `json:"toolCalls"`
	Brain      Brain       `json:"brain"`
	Usage      *UsageTotal `json:"usage"`
}

type UsageTotal struct {
	InputTokens  int `json:"inputTokens"`
	OutputTokens int `json:"outputTokens"`
}

type AttachmentRef struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	MimeType string `json:"mimeType"`
	Size     int64  `json:"size"`
	URL      string `json:"url"`
}

type FileSource struct {
	Root string `json:"root"`
	Path string `json:"path"`
}

type SentFile struct {
	AttachmentRef
	Source FileSource `json:"source"`
}

type FilesData struct {
	Files []SentFile `json:"files"`
}
