// Package domain holds the Go types of every object in docs/PROTOCOL.md.
// JSON tags match the protocol exactly. Nullable protocol fields are
// pointers or nil slices without omitempty; lists that are never null are
// normalized with the helpers in this package before they are sent.
package domain

import (
	"encoding/json"
	"time"

	"acorn/internal/runtime"

	"acorn/internal/appevents"
)

// Brain selects what runs a bot. It is the same type the runtime contract uses.
type Brain = runtime.Brain

// ServerInfo describes the server (GET /api/info).
type ServerInfo struct {
	Name          string `json:"name"`
	Version       string `json:"version"`
	SetupComplete bool   `json:"setupComplete"`
	Hostname      string `json:"hostname"`
	OS            string `json:"os"`
	Arch          string `json:"arch"`
	DataDir       string `json:"dataDir"`
	UptimeSeconds int64  `json:"uptimeSeconds"`
}

// Platforms of a device.
const (
	PlatformMacOS = "macos"
	PlatformIOS   = "ios"
	PlatformCLI   = "cli"
)

// Device is a paired client.
type Device struct {
	ID         string                `json:"id"`
	Name       string                `json:"name"`
	Platform   string                `json:"platform"`
	CreatedAt  time.Time             `json:"createdAt"`
	LastSeenAt time.Time             `json:"lastSeenAt"`
	Online     bool                  `json:"online"`
	Computer   *ComputerCapabilities `json:"computer"`
}

// ComputerCapabilities is what a client computer offers to bots.
type ComputerCapabilities struct {
	Enabled       bool   `json:"enabled"`
	Screen        bool   `json:"screen"`
	Accessibility bool   `json:"accessibility"`
	Shell         bool   `json:"shell"`
	AppleScript   bool   `json:"appleScript"`
	DisplayName   string `json:"displayName"`
}

// Approval presets.
const (
	PresetAutonomous = "autonomous"
	PresetBalanced   = "balanced"
	PresetCareful    = "careful"
)

// Bot is one persistent bot.
type Bot struct {
	ID              string         `json:"id"`
	Handle          string         `json:"handle"`
	Name            string         `json:"name"`
	Role            string         `json:"role"`
	Avatar          Avatar         `json:"avatar"`
	Instructions    string         `json:"instructions"`
	Brain           Brain          `json:"brain"`
	Permissions     BotPermissions `json:"permissions"`
	ApprovalPreset  string         `json:"approvalPreset"`
	ConnectionIDs   []string       `json:"connectionIds"`
	SecretIDs       []string       `json:"secretIds"` // nil = all secrets
	Status          BotStatus      `json:"status"`
	ThreadID        string         `json:"threadId"`
	CreatedAt       time.Time      `json:"createdAt"`
	UpdatedAt       time.Time      `json:"updatedAt"`
	UnreadCount     int            `json:"unreadCount"`
	LastReadSeq     int64          `json:"lastReadSeq"` // the thread is read up to here
	LastItemPreview *string        `json:"lastItemPreview"`
	LastActivityAt  time.Time      `json:"lastActivityAt"`
	// Fallback is the brain that stands in for Brain; nil = the server's
	// default. FallbackNow is set while it does.
	Fallback    *Fallback    `json:"fallback,omitempty"`
	FallbackNow *FallbackNow `json:"fallbackNow,omitempty"`
	// Context is how full the chat's session is (nil = not known).
	Context *BotContext `json:"context,omitempty"`
	// Voice is how the bot sounds (nil = the voice from Settings).
	Voice *BotVoice `json:"voice,omitempty"`
}

// BotVoice is the bot's own voice: one of the ElevenLabs account for calls
// and reading aloud, and one of the device for when ElevenLabs cannot speak.
// An empty id means "as in Settings".
type BotVoice struct {
	ID         string `json:"id,omitempty"`
	Name       string `json:"name,omitempty"`
	System     string `json:"system,omitempty"`     // AVSpeechSynthesisVoice identifier
	SystemName string `json:"systemName,omitempty"` // shown where that voice is missing
}

// Group is a chat of the user with several bots. It has its own thread;
// MemberIDs are in order, the first is the lead.
type Group struct {
	ID              string      `json:"id"`
	Name            string      `json:"name"`
	MemberIDs       []string    `json:"memberIds"`
	MaxAnswers      int         `json:"maxAnswers"`
	ThreadID        string      `json:"threadId"`
	Status          GroupStatus `json:"status"`
	CreatedAt       time.Time   `json:"createdAt"`
	UpdatedAt       time.Time   `json:"updatedAt"`
	UnreadCount     int         `json:"unreadCount"`
	LastReadSeq     int64       `json:"lastReadSeq"`
	LastItemPreview *string     `json:"lastItemPreview"`
	LastActivityAt  time.Time   `json:"lastActivityAt"`
}

// GroupStatus is the live state of a group: which member works on it now.
type GroupStatus struct {
	State         string  `json:"state"`
	BotID         *string `json:"botId"`
	Detail        *string `json:"detail"`
	Doing         string  `json:"doing,omitempty"`
	QueueLength   int     `json:"queueLength"`
	CurrentTurnID *string `json:"currentTurnId"`
}

// GroupInput creates or (partially) updates a group.
type GroupInput struct {
	Name       *string  `json:"name,omitempty"`
	MemberIDs  []string `json:"memberIds,omitempty"`
	MaxAnswers *int     `json:"maxAnswers,omitempty"`
}

// Group limits.
const (
	GroupMinMembers        = 2
	GroupMaxMembers        = 10
	GroupDefaultMaxAnswers = 3
)

// Avatar is drawn by clients as a tangram: seven tiles in seven shades of
// Colors that form Shape. Without a shape the clients pick one from Seed.
type Avatar struct {
	Emoji  *string  `json:"emoji"`
	Colors []string `json:"colors"`
	Seed   int64    `json:"seed"`
	Shape  string   `json:"shape,omitempty"`
}

// AvatarShapes are the shapes the clients can draw.
var AvatarShapes = []string{"fox", "owl", "cat", "rabbit", "dog", "fish", "whale", "bird",
	"rocket", "boat", "house", "acorn", "mug", "scholar", "crown", "gem"}

// BotPermissions gate Acorn tools.
type BotPermissions struct {
	ManageBots  bool `json:"manageBots"`
	UseComputer bool `json:"useComputer"`
	Shell       bool `json:"shell"`
	Network     bool `json:"network"`
	MessageBots bool `json:"messageBots"`
}

// Bot states.
const (
	StateIdle            = "idle"
	StateThinking        = "thinking"
	StateWorking         = "working"
	StateWaitingApproval = "waiting_approval"
	StateOffline         = "offline"
	StateError           = "error"
)

// What a working bot does (BotStatus.Doing).
const (
	DoingReading  = "reading"
	DoingWriting  = "writing"
	DoingComputer = "computer"
)

// BotStatus is the live state of a bot.
type BotStatus struct {
	State  string  `json:"state"`
	Detail *string `json:"detail"`
	// Doing is what a busy bot does right now, for its avatar. Empty while
	// it thinks, or when no picture fits.
	Doing         string  `json:"doing,omitempty"`
	QueueLength   int     `json:"queueLength"`
	CurrentTurnID *string `json:"currentTurnId"`
	// Queue lists the items of the waiting inputs in the order they run
	// (inputs without an item, such as system notices, are left out).
	Queue []string `json:"queue"`
	// CanSteer says that the running turn takes a queued message without
	// stopping (the brain supports it). False when idle.
	CanSteer bool `json:"canSteer"`
	// Beside lists the routine runs that work next to the chat, each in a
	// session of its own. They do not make the bot busy.
	Beside []BesideRun `json:"beside,omitempty"`
	// Answers lists the turns in which the bot talks with the user while the
	// turn of CurrentTurnID goes on. When only they run, the fields above
	// describe the first of them.
	Answers []AnswerNow `json:"answers,omitempty"`
	// Free says that a message sent now is answered at once, although the
	// bot works.
	Free bool `json:"free,omitempty"`
}

// AnswerNow is a turn that answers the user beside a long one.
type AnswerNow struct {
	TurnID string  `json:"turnId"`
	State  string  `json:"state"`
	Detail *string `json:"detail"`
	Doing  string  `json:"doing,omitempty"`
}

// BotInput creates or (partially) updates a bot. Pointer fields that are
// nil are left unchanged on update.
type BotInput struct {
	Handle         *string         `json:"handle,omitempty"`
	Name           *string         `json:"name,omitempty"`
	Role           *string         `json:"role,omitempty"`
	Avatar         *Avatar         `json:"avatar,omitempty"`
	Instructions   *string         `json:"instructions,omitempty"`
	Brain          *Brain          `json:"brain,omitempty"`
	Permissions    *BotPermissions `json:"permissions,omitempty"`
	ApprovalPreset *string         `json:"approvalPreset,omitempty"`
	ConnectionIDs  *[]string       `json:"connectionIds,omitempty"`
	// SecretIDs uses Optional so that an explicit null ("all secrets") can be
	// told apart from a missing field.
	SecretIDs Optional[[]string] `json:"secretIds"`
	Fallback  *Fallback          `json:"fallback,omitempty"`
	// Voice: null goes back to the voice from Settings.
	Voice Optional[BotVoice] `json:"voice"`
}

// BotTemplate is a starter role.
type BotTemplate struct {
	ID                string         `json:"id"`
	Name              string         `json:"name"`
	Role              string         `json:"role"`
	Instructions      string         `json:"instructions"`
	Avatar            Avatar         `json:"avatar"`
	Permissions       BotPermissions `json:"permissions"`
	SuggestedRoutines []RoutineInput `json:"suggestedRoutines"`
}

// Item statuses.
const (
	ItemQueued    = "queued"
	ItemStreaming = "streaming"
	ItemDone      = "done"
	ItemError     = "error"
	ItemCancelled = "cancelled"
)

// Item kinds.
const (
	KindUserMessage      = "user_message"
	KindAssistantMessage = "assistant_message"
	KindThinking         = "thinking"
	KindToolCall         = "tool_call"
	KindApproval         = "approval"
	KindPlan             = "plan"
	KindBotMessage       = "bot_message"
	KindRoutineRun       = "routine_run"
	KindHandoff          = "handoff"
	KindCompaction       = "compaction"
	KindSystem           = "system"
	KindError            = "error"
	KindTurnSummary      = "turn_summary"
	// KindFiles is a bot sending files into the thread (attach_file).
	KindFiles = "files"
	// KindPage is a card for a page a bot created or changed in a turn.
	KindPage = "page"
	// KindSignIn, KindRoutineNotice and KindRoutineSuggestion: see
	// routines.go.
)

// Item is one entry of a thread.
type Item struct {
	ID        string          `json:"id"`
	ThreadID  string          `json:"threadId"`
	Seq       int64           `json:"seq"`
	TurnID    *string         `json:"turnId"`
	Kind      string          `json:"kind"`
	Author    Author          `json:"author"`
	CreatedAt time.Time       `json:"createdAt"`
	UpdatedAt time.Time       `json:"updatedAt"`
	Status    string          `json:"status"`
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
	BotID    string `json:"botId"`
	ThreadID string `json:"threadId"`
	ItemID   string `json:"itemId"`
	Seq      int64  `json:"seq"`
	Kind     string `json:"kind"`
	Author   Author `json:"author"`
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

// Message source kinds.
const (
	SourceTelegram = "telegram"
	SourceEmail    = "email"
)

// MessageSource is the channel a user message came in through.
type MessageSource struct {
	Kind      string `json:"kind"` // telegram | email
	ChannelID string `json:"channelId"`
	// Ref is the channel's own address of the conversation: the Telegram
	// chat id; for email the mail's id at the provider.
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
	Trigger string  `json:"trigger,omitempty"`
	Detail  *string `json:"detail,omitempty"`
	Context *string `json:"context,omitempty"`
	// Beside: the run has a session of its own next to the chat.
	Beside bool `json:"beside,omitempty"`
}

// Handoff modes.
const (
	HandoffNative     = "native"
	HandoffSummary    = "summary"
	HandoffTranscript = "transcript"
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

// Page formats.
const (
	PageMarkdown = "markdown"
	PageHTML     = "html"
)

// Page is a document a bot keeps up to date.
type Page struct {
	ID      string `json:"id"`
	BotID   string `json:"botId"`
	Name    string `json:"name"`
	Title   string `json:"title"`
	Format  string `json:"format"`
	Version int    `json:"version"`
	// Excerpt is the start of the page as plain text (for cards and lists).
	Excerpt   string    `json:"excerpt"`
	Size      int       `json:"size"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
	// UpdatedBy is "bot" or "user" (a restore).
	UpdatedBy string  `json:"updatedBy"`
	Content   *string `json:"content,omitempty"`
}

// PageVersion is one kept version of a page.
type PageVersion struct {
	PageID  string `json:"pageId"`
	Version int    `json:"version"`
	Title   string `json:"title"`
	Format  string `json:"format"`
	Size    int    `json:"size"`
	// Source is "write", "update" or "restore".
	Source       string    `json:"source"`
	RestoredFrom *int      `json:"restoredFrom,omitempty"`
	CreatedAt    time.Time `json:"createdAt"`
	Content      *string   `json:"content,omitempty"`
}

// PageCardData is the data of a page item.
type PageCardData struct {
	PageID  string `json:"pageId"`
	Name    string `json:"name"`
	Title   string `json:"title"`
	Format  string `json:"format"`
	Version int    `json:"version"`
	// Action is "created" or "updated".
	Action  string `json:"action"`
	Excerpt string `json:"excerpt"`
}

// Upload is a stored upload (server side record).
type Upload struct {
	AttachmentRef
	Path      string
	CreatedAt time.Time
}

// Turn is one run of the brain.
type Turn struct {
	ID          string
	ThreadID    string
	BotID       string
	Trigger     string // user | bot | routine | system
	Status      string // running | completed | cancelled | error
	Brain       Brain
	InputItemID string
	StartedAt   time.Time
	FinishedAt  *time.Time
	Error       string
}

// RuntimeSession records a runtime session for resume.
type RuntimeSession struct {
	BotID     string
	Harness   string
	Brain     Brain
	SessionID string
	// CostUSD is what the agent said the session has cost so far. The agent
	// goes on counting from there when the session is opened again.
	CostUSD   float64 `json:",omitempty"`
	UpdatedAt time.Time
}

// HarnessKey identifies the agent/provider of a brain.
func HarnessKey(b Brain) string { return b.Kind + ":" + b.AgentID + ":" + b.Provider }

// AgentInfo describes an ACP agent.
type AgentInfo struct {
	ID          string       `json:"id"`
	Name        string       `json:"name"`
	Description string       `json:"description"`
	Icon        *string      `json:"icon"`
	Version     string       `json:"version"`
	Installed   bool         `json:"installed"`
	Installing  bool         `json:"installing"`
	Auth        string       `json:"auth"` // ok | required | unknown
	AuthMethods []AuthMethod `json:"authMethods"`
	Ready       bool         `json:"ready"`
	Featured    bool         `json:"featured"`
	Models      []ModelInfo  `json:"models"`
	LastError   *string      `json:"lastError"`
	// Version is the newest version; bots run on InstalledVersion.
	InstalledVersion string `json:"installedVersion"`
	UpdateAvailable  bool   `json:"updateAvailable"`
	Updating         bool   `json:"updating"`
	// UpdateError says why the last update did not work; the agent goes on
	// with the version it has.
	UpdateError *string `json:"updateError"`
}

// AgentSettings is what holds for all agents.
type AgentSettings struct {
	// AutoUpdate installs a new version a day after it came out.
	AutoUpdate bool `json:"autoUpdate"`
}

// AuthMethod is a sign-in method of an agent.
type AuthMethod struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

// ModelInfo describes a model.
type ModelInfo struct {
	ID            string        `json:"id"`
	Name          string        `json:"name"`
	Description   *string       `json:"description"`
	ContextWindow *int          `json:"contextWindow"`
	Options       []ModelOption `json:"options"`
}

// ModelOption is a tunable of a model (e.g. effort).
type ModelOption struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Values  []string `json:"values"`
	Default string   `json:"default"`
}

// Provider kinds.
const (
	ProviderAnthropic        = "anthropic"
	ProviderOpenAI           = "openai"
	ProviderOpenRouter       = "openrouter"
	ProviderGoogle           = "google"
	ProviderOpenAICompatible = "openai_compatible"
	ProviderElevenLabs       = "elevenlabs" // voice, not a brain
)

// ProviderInfo describes an API-key provider.
type ProviderInfo struct {
	ID         string      `json:"id"`
	Name       string      `json:"name"`
	Kind       string      `json:"kind"`
	Purpose    string      `json:"purpose"` // "brain" or "voice"
	Configured bool        `json:"configured"`
	BaseURL    *string     `json:"baseUrl"`
	KeyHint    *string     `json:"keyHint"`
	Models     []ModelInfo `json:"models"`
	LastError  *string     `json:"lastError"`
}

// ProviderPurpose is "voice" for voice providers and "brain" for the rest.
func ProviderPurpose(kind string) string {
	if kind == ProviderElevenLabs {
		return "voice"
	}
	return "brain"
}

// ProviderInput is the body of PUT /api/providers/{id}.
type ProviderInput struct {
	APIKey  *string `json:"apiKey,omitempty"`
	BaseURL *string `json:"baseUrl,omitempty"`
	Name    *string `json:"name,omitempty"`
	Enabled *bool   `json:"enabled,omitempty"`
}

// Provider is a stored provider (server side record, key sealed).
type Provider struct {
	ID        string
	Name      string
	Kind      string
	BaseURL   string
	KeySealed []byte
	KeyHint   string
	Enabled   bool
	CreatedAt time.Time
	UpdatedAt time.Time
}

// BrainsResponse is GET /api/brains.
type BrainsResponse struct {
	Agents    []AgentInfo    `json:"agents"`
	Providers []ProviderInfo `json:"providers"`
	// Favorites are the models the user marked, in the order they did it.
	// A model of an agent that is gone stays in the list.
	Favorites []FavoriteModel `json:"favorites"`
}

// FavoriteModel names a model of an agent ("acp") or a provider ("api").
type FavoriteModel struct {
	Kind     string `json:"kind"`
	AgentID  string `json:"agentId,omitempty"`
	Provider string `json:"provider,omitempty"`
	Model    string `json:"model"`
}

// Login flow states.
const (
	LoginStarting    = "starting"
	LoginWaitingUser = "waiting_user"
	LoginVerifying   = "verifying"
	LoginSucceeded   = "succeeded"
	LoginFailed      = "failed"
	LoginCancelled   = "cancelled"
)

// LoginFlow is an agent sign-in running on the server.
type LoginFlow struct {
	ID          string    `json:"id"`
	AgentID     string    `json:"agentId"`
	State       string    `json:"state"`
	URL         *string   `json:"url"`
	UserCode    *string   `json:"userCode"`
	NeedsInput  bool      `json:"needsInput"`
	InputPrompt *string   `json:"inputPrompt"`
	Output      string    `json:"output"`
	Message     *string   `json:"message"`
	StartedAt   time.Time `json:"startedAt"`
}

// Memory kinds and sources.
const (
	MemoryCore    = "core"
	MemoryFact    = "fact"
	MemoryEpisode = "episode"

	SourceBot = "bot"
	// SourceOutside: other people said it, in a mail or on a page. See
	// Memory.SaidBy.
	SourceOutside = "outside"
	SourceUser    = "user"
	SourceAuto    = "auto"
)

// Memory is one remembered thing.
type Memory struct {
	ID      string  `json:"id"`
	BotID   *string `json:"botId"`
	Kind    string  `json:"kind"`
	Content string  `json:"content"`
	Pinned  bool    `json:"pinned"`
	Source  string  `json:"source"`
	// SaidBy names who said it when Source is "outside".
	SaidBy string `json:"saidBy,omitempty"`
	// Over is the memory that this newer report of others is about. It
	// stands next to it and does not replace it.
	Over string `json:"over,omitempty"`
	// Past holds the earlier values, the newest first, one on a line:
	// "until 3 Mar 2027: …".
	Past      string    `json:"past,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// Schedule types.
const (
	ScheduleCron     = "cron"
	ScheduleInterval = "interval"
	ScheduleOnce     = "once"
)

// Schedule says when a routine runs.
type Schedule struct {
	Type         string     `json:"type"`
	Cron         string     `json:"cron,omitempty"`
	Timezone     string     `json:"timezone,omitempty"`
	EverySeconds int64      `json:"everySeconds,omitempty"`
	At           *time.Time `json:"at,omitempty"`
}

// Notify policies.
const (
	NotifyAlways     = "always"
	NotifyOnFindings = "on_findings"
	NotifyNever      = "never"
)

// RoutineInput creates a routine. A routine starts on its triggers; when
// Triggers is nil and Schedule is set, the schedule is its one trigger
// (the form older clients send).
type RoutineInput struct {
	BotID    string    `json:"botId"`
	Name     string    `json:"name"`
	Prompt   string    `json:"prompt"`
	Schedule Schedule  `json:"schedule,omitzero"`
	Triggers []Trigger `json:"triggers"`
	Enabled  bool      `json:"enabled"`
	Notify   string    `json:"notify"`
	RoutineOptions
}

// RoutinePatch partially updates a routine. Schedule replaces the first
// schedule trigger (or adds one); Triggers replaces the whole list.
type RoutinePatch struct {
	Name     *string    `json:"name,omitempty"`
	Prompt   *string    `json:"prompt,omitempty"`
	Schedule *Schedule  `json:"schedule,omitempty"`
	Triggers *[]Trigger `json:"triggers,omitempty"`
	Enabled  *bool      `json:"enabled,omitempty"`
	Notify   *string    `json:"notify,omitempty"`
	RoutineOptionsPatch
}

// Routine is a prompt a bot runs when one of its triggers fires.
type Routine struct {
	RoutineInput
	ID            string     `json:"id"`
	CreatedBy     string     `json:"createdBy"` // user | bot
	LastRunAt     *time.Time `json:"lastRunAt"`
	NextRunAt     *time.Time `json:"nextRunAt"`
	LastStatus    *string    `json:"lastStatus"`
	HumanSchedule string     `json:"humanSchedule"`
	// Running is true while a run of the routine is queued or running.
	Running bool `json:"running"`
	RoutineProgress
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// Trigger types. TriggerManual is used for runs only ("Run now").
const (
	TriggerSchedule = "schedule"
	TriggerWebhook  = "webhook"
	TriggerWatch    = "watch"
	TriggerEvent    = "event"
	TriggerManual   = "manual"
)

// Trigger starts a routine. Exactly one of Schedule, Webhook, Watch and
// Event is set, by Type. State is kept by the server; clients send it back or leave
// it out, it is ignored on input (except State.Paused).
type Trigger struct {
	ID        string         `json:"id"`
	Type      string         `json:"type"`
	Schedule  *Schedule      `json:"schedule,omitempty"`
	Webhook   *WebhookConfig `json:"webhook,omitempty"`
	Watch     *WatchConfig   `json:"watch,omitempty"`
	Event     *EventConfig   `json:"event,omitempty"`
	Paused    bool           `json:"paused"`
	HumanText string         `json:"humanText"`
	State     TriggerState   `json:"state"`
	CreatedAt time.Time      `json:"createdAt"`

	RoutineID string `json:"-"`
}

// WebhookConfig is what a client sees of a webhook trigger. The key and the
// signing secret are never part of it (see the trigger key endpoints).
type WebhookConfig struct {
	// URL is the address to POST to: absolute when the server knows its
	// public address, else a path on the server ("/hooks/routines/<id>").
	URL     string `json:"url"`
	KeyHint string `json:"keyHint"`
	// Signed is true when a signing secret is set: a request with a valid
	// Standard Webhooks signature is accepted without the key.
	Signed bool `json:"signed"`
}

// EventConfig starts a run for things that happen in an app: new mail, a
// GitHub or Linear event, a date in the calendar.
type EventConfig struct {
	Source string `json:"source"` // github | linear | email | calendar
	// AccountID is the sign-in to use ("" = none: public GitHub
	// repositories, and the calendar of the user's devices).
	AccountID string             `json:"accountId,omitempty"`
	Events    []string           `json:"events"`
	Filters   []appevents.Filter `json:"filters,omitempty"`
	// Repos are GitHub repositories, "owner/name".
	Repos []string `json:"repos,omitempty"`
	// Folder of the mailbox; "" = the inbox.
	Folder string `json:"folder,omitempty"`
	// LeadMinutes is how long before its start a date counts as soon.
	LeadMinutes int `json:"leadMinutes,omitempty"`
	// URL and Signed are set by the server: the address for webhooks of the
	// app, and whether its signing secret is stored, so that events come at
	// once. Without it the server asks the app every few minutes.
	URL    string `json:"url,omitempty"`
	Signed bool   `json:"signed,omitempty"`
}

// EventAccount is a sign-in to an app whose events start routines. Its
// password or token is never sent to a client.
type EventAccount struct {
	ID     string `json:"id"`
	Source string `json:"source"`
	// Name is who is signed in: a mail address, a GitHub login, "Anna · Acme".
	Name string `json:"name"`
	// Mailbox settings.
	Address string `json:"address,omitempty"`
	User    string `json:"user,omitempty"`
	Host    string `json:"host,omitempty"`
	Port    int    `json:"port,omitempty"`
	// SecretID is a stored secret that holds the token, instead of an own one.
	SecretID  string    `json:"secretId,omitempty"`
	Hint      string    `json:"hint,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
}

// Watch source kinds.
const (
	WatchURL     = "url"
	WatchCommand = "command"
	WatchFile    = "file"
	WatchMCP     = "mcp"
)

// WatchConfig checks a source at an interval, without a model call; only
// a change starts a run.
type WatchConfig struct {
	Source       WatchSource `json:"source"`
	EverySeconds int64       `json:"everySeconds"`
	// PostNoChanges writes a short note in the bot's thread after a check
	// that found no change.
	PostNoChanges bool `json:"postNoChanges"`
}

// WatchSource is what a watch checks.
type WatchSource struct {
	Kind string `json:"kind"` // url | command | file | mcp
	// url
	URL      string `json:"url,omitempty"`
	Selector string `json:"selector,omitempty"` // CSS selector (HTML pages)
	// Contains keeps only the lines that contain this text (any kind).
	Contains string `json:"contains,omitempty"`
	// command (run in the bot's sandbox, in its home folder)
	Command string `json:"command,omitempty"`
	// file: a file or folder in the bot's home ("notes/todo.md")
	Path string `json:"path,omitempty"`
	// mcp: a tool of one of the bot's connections
	ConnectionID string          `json:"connectionId,omitempty"`
	Tool         string          `json:"tool,omitempty"`
	Arguments    json.RawMessage `json:"arguments,omitempty"`
}

// TriggerState is kept by the server.
type TriggerState struct {
	// NextRunAt: next scheduled run (schedule) or next check (watch).
	NextRunAt   *time.Time `json:"nextRunAt"`
	LastFiredAt *time.Time `json:"lastFiredAt"`
	// PausedReason says why the server paused the trigger by itself.
	PausedReason *string `json:"pausedReason"`
	// PausedItemID is the card in the thread that says so.
	PausedItemID *string `json:"pausedItemId,omitempty"`
	// Watch checks.
	LastCheckAt  *time.Time `json:"lastCheckAt,omitempty"`
	LastChangeAt *time.Time `json:"lastChangeAt,omitempty"`
	LastError    *string    `json:"lastError,omitempty"`
	Failures     int        `json:"failures,omitempty"`
	HasBaseline  bool       `json:"hasBaseline,omitempty"`
	// GroupUntil: events wait until then, so that many at once make one run.
	GroupUntil *time.Time `json:"groupUntil,omitempty"`
	// Waiting is how many events wait for a run.
	Waiting int `json:"waiting,omitempty"`
}

// Routine run statuses.
const (
	RunRunning = "running"
	RunOK      = "ok"
	RunError   = "error"
	RunSkipped = "skipped"
)

// RoutineRun is one firing of a routine.
type RoutineRun struct {
	ID           string     `json:"id"`
	RoutineID    string     `json:"routineId"`
	StartedAt    time.Time  `json:"startedAt"`
	FinishedAt   *time.Time `json:"finishedAt"`
	Status       string     `json:"status"`
	ItemID       *string    `json:"itemId"`
	ItemSeq      *int64     `json:"itemSeq"`
	ScheduledFor time.Time  `json:"scheduledFor"`
	// Trigger is what started it: schedule | webhook | watch | event | manual.
	Trigger   string  `json:"trigger"`
	TriggerID *string `json:"triggerId"`
	// Detail says more about the start ("POST, JSON, 2 KB", "3 lines changed").
	Detail *string `json:"detail"`
	// Reason says why it failed or was skipped.
	Reason *string `json:"reason"`
	// Missed is how many runs did not happen while the server was off, for
	// a run that stands for them.
	Missed int `json:"missed,omitempty"`
	// Context is what the run gets after the routine's prompt (a webhook
	// request, what changed). Not stored on the run; in the item's data.
	Context string `json:"-"`
}

// Approval states, decisions, risks and actions.
const (
	ApprovalPending   = "pending"
	ApprovalAllowed   = "allowed"
	ApprovalDenied    = "denied"
	ApprovalExpired   = "expired"
	ApprovalCancelled = "cancelled"

	DecisionAllowOnce   = "allow_once"
	DecisionAllowAlways = "allow_always"
	DecisionDeny        = "deny"
	DecisionDenyAlways  = "deny_always"

	RiskLow    = "low"
	RiskMedium = "medium"
	RiskHigh   = "high"

	ActionAllow = "allow"
	ActionDeny  = "deny"
	ActionAsk   = "ask"
)

// ApprovalOption is one answer offered on an approval card.
type ApprovalOption struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Kind string `json:"kind"`
}

// ApprovalRequest is a pending (or decided) question to the user.
type ApprovalRequest struct {
	ID        string           `json:"id"`
	BotID     string           `json:"botId"`
	ThreadID  string           `json:"threadId"`
	ItemID    string           `json:"itemId"`
	TurnID    string           `json:"turnId"`
	Title     string           `json:"title"`
	Kind      string           `json:"kind"`
	Server    string           `json:"server"`
	Tool      string           `json:"tool"`
	Input     json.RawMessage  `json:"input"`
	Preview   *string          `json:"preview"`
	Risk      string           `json:"risk"`
	Options   []ApprovalOption `json:"options"`
	State     string           `json:"state"`
	DecidedBy *string          `json:"decidedBy"`
	RuleID    *string          `json:"ruleId"`
	CreatedAt time.Time        `json:"createdAt"`
	DecidedAt *time.Time       `json:"decidedAt"`
	// Answer is the chosen option id (for ask_user questions) or the note.
	Answer *string `json:"answer,omitempty"`
	// ExpiresAt is when the request ends without an answer (nil = it waits
	// until it is answered).
	ExpiresAt *time.Time `json:"expiresAt,omitempty"`
	ApprovalDetails
}

// RuleMatch selects what an approval rule applies to. Empty fields match all.
type RuleMatch struct {
	Kind    string `json:"kind,omitempty"`
	Server  string `json:"server,omitempty"`
	Tool    string `json:"tool,omitempty"`
	Pattern string `json:"pattern,omitempty"`
	// Exact compares every field letter by letter: "*" and "?" are then
	// ordinary characters. Rules made on a card use it, because a command or
	// an address may contain them.
	Exact bool `json:"exact,omitempty"`
}

// ApprovalRule decides requests without asking.
type ApprovalRule struct {
	ID          string    `json:"id"`
	BotID       *string   `json:"botId"`
	Match       RuleMatch `json:"match"`
	Action      string    `json:"action"`
	Description string    `json:"description"`
	CreatedAt   time.Time `json:"createdAt"`
	Hits        int64     `json:"hits"`
}

// ApprovalRuleInput creates or patches a rule.
type ApprovalRuleInput struct {
	BotID       Optional[string] `json:"botId"`
	Match       *RuleMatch       `json:"match,omitempty"`
	Action      *string          `json:"action,omitempty"`
	Description *string          `json:"description,omitempty"`
}

// Secret is the public view of a secret (never the value).
type Secret struct {
	ID          string     `json:"id"`
	Name        string     `json:"name"`
	Label       string     `json:"label"`
	Description string     `json:"description"`
	BotIDs      []string   `json:"botIds"`
	ValueHint   string     `json:"valueHint"`
	CreatedAt   time.Time  `json:"createdAt"`
	UpdatedAt   time.Time  `json:"updatedAt"`
	LastUsedAt  *time.Time `json:"lastUsedAt"`
	UseCount    int64      `json:"useCount"`
}

// SecretInput creates or patches a secret.
type SecretInput struct {
	Name        *string            `json:"name,omitempty"`
	Label       *string            `json:"label,omitempty"`
	Value       *string            `json:"value,omitempty"`
	Description *string            `json:"description,omitempty"`
	BotIDs      Optional[[]string] `json:"botIds"`
}

// NameValue is a header or env entry of a connection. Exactly one of Value
// or SecretRef is set; SecretRef names a secret.
type NameValue struct {
	Name      string  `json:"name"`
	Value     *string `json:"value,omitempty"`
	SecretRef *string `json:"secretRef,omitempty"`
}

// ConnectionInput creates a connection.
type ConnectionInput struct {
	Name      string      `json:"name"`
	Transport string      `json:"transport"` // http | stdio
	URL       *string     `json:"url,omitempty"`
	Headers   []NameValue `json:"headers,omitempty"`
	Command   *string     `json:"command,omitempty"`
	Args      []string    `json:"args,omitempty"`
	Env       []NameValue `json:"env,omitempty"`
	BotIDs    []string    `json:"botIds"`
}

// ConnectionTool is a cached tool of a connection.
type ConnectionTool struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	ReadOnly    *bool  `json:"readOnly"`
	Destructive *bool  `json:"destructive"`
}

// Connection is a user MCP server.
type Connection struct {
	ConnectionInput
	ID        string           `json:"id"`
	Status    string           `json:"status"` // ok | needs_auth | error | unknown
	Auth      string           `json:"auth"`   // none | oauth | header
	Tools     []ConnectionTool `json:"tools"`
	LastError *string          `json:"lastError"`
	CreatedAt time.Time        `json:"createdAt"`
	UpdatedAt time.Time        `json:"updatedAt"`
	// OAuthSealed is the sealed OAuth token blob; never sent to clients.
	OAuthSealed []byte `json:"-"`
}

// ConnectionTemplate is a well-known MCP server.
type ConnectionTemplate struct {
	ID          string          `json:"id"`
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Icon        *string         `json:"icon"`
	Input       ConnectionInput `json:"input"`
	Auth        string          `json:"auth"`
	Secrets     []string        `json:"secrets"`
	// Needs lists what the user must provide (sign-in, secrets, inputs for
	// {{input:ID}} placeholders in Input.Args).
	Needs   []TemplateNeed `json:"needs"`
	DocsURL *string        `json:"docsUrl"`
}

// TemplateNeed is one thing a connection template needs from the user.
type TemplateNeed struct {
	// Kind is "signin", "secret" or "input".
	Kind        string  `json:"kind"`
	ID          *string `json:"id,omitempty"`
	Label       string  `json:"label"`
	Description string  `json:"description"`
	URL         *string `json:"url,omitempty"`
}

// FileEntry is one file or folder.
type FileEntry struct {
	Name       string    `json:"name"`
	Path       string    `json:"path"`
	IsDir      bool      `json:"isDir"`
	Size       int64     `json:"size"`
	ModifiedAt time.Time `json:"modifiedAt"`
	MimeType   string    `json:"mimeType"`
}

// Notification is shown in the inbox.
type Notification struct {
	ID        string    `json:"id"`
	BotID     string    `json:"botId"`
	Title     string    `json:"title"`
	Body      string    `json:"body"`
	ItemID    *string   `json:"itemId"`
	CreatedAt time.Time `json:"createdAt"`
	Read      bool      `json:"read"`
	// SnoozedUntil hides it from the inbox until then; ReturnedAt is when
	// the last snooze ended.
	SnoozedUntil *time.Time `json:"snoozedUntil,omitempty"`
	ReturnedAt   *time.Time `json:"returnedAt,omitempty"`
}
