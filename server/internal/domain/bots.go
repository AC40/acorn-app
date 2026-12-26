package domain

import (
	"slices"
	"time"
)

// Preset says how much a bot may do without asking.
type Preset string

const (
	PresetAutonomous Preset = "autonomous"
	PresetBalanced   Preset = "balanced"
	PresetCareful    Preset = "careful"
)

// Valid reports whether p is one of the presets.
func (p Preset) Valid() bool {
	return p == PresetAutonomous || p == PresetBalanced || p == PresetCareful
}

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
	ApprovalPreset  Preset         `json:"approvalPreset"`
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
	// Limits are the bot's own limits for its programs (nil = as for all).
	Limits *BotLimits `json:"limits,omitempty"`
}

// BotVoice is the bot's own voice: one of the voice provider for calls and
// reading aloud, and one of the device for when that provider cannot speak.
// An empty id means "as in Settings".
type BotVoice struct {
	ID   string `json:"id,omitempty"`
	Name string `json:"name,omitempty"`
	// Provider is whose voice ID is ("" = ElevenLabs). While another provider
	// speaks, the bot uses the voice from Settings.
	Provider   string `json:"provider,omitempty"`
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

// Has reports whether a bot is a member.
func (g Group) Has(botID string) bool { return slices.Contains(g.MemberIDs, botID) }

// GroupStatus is the live state of a group: which member works on it now.
type GroupStatus struct {
	State         BotState `json:"state"`
	BotID         *string  `json:"botId"`
	Detail        *string  `json:"detail"`
	Doing         string   `json:"doing,omitempty"`
	QueueLength   int      `json:"queueLength"`
	CurrentTurnID *string  `json:"currentTurnId"`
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
	// Internet is what the bot reaches; "" is a bot that was made before there
	// was a choice. Network follows it.
	Internet InternetMode `json:"internet"`
	// Sites are the websites for InternetSites. They stay when it changes.
	Sites []string `json:"sites,omitempty"`
}

// BotState says what a bot does now.
type BotState string

const (
	StateIdle            BotState = "idle"
	StateThinking        BotState = "thinking"
	StateWorking         BotState = "working"
	StateWaitingApproval BotState = "waiting_approval"
	StateOffline         BotState = "offline"
	StateError           BotState = "error"
)

// What a working bot does (BotStatus.Doing).
const (
	DoingReading  = "reading"
	DoingWriting  = "writing"
	DoingComputer = "computer"
)

// BotStatus is the live state of a bot.
type BotStatus struct {
	State  BotState `json:"state"`
	Detail *string  `json:"detail"`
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
	TurnID string   `json:"turnId"`
	State  BotState `json:"state"`
	Detail *string  `json:"detail"`
	Doing  string   `json:"doing,omitempty"`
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
	ApprovalPreset *Preset         `json:"approvalPreset,omitempty"`
	ConnectionIDs  *[]string       `json:"connectionIds,omitempty"`
	// SecretIDs uses Optional so that an explicit null ("all secrets") can be
	// told apart from a missing field.
	SecretIDs Optional[[]string] `json:"secretIds"`
	Fallback  *Fallback          `json:"fallback,omitempty"`
	// Voice: null goes back to the voice from Settings.
	Voice Optional[BotVoice] `json:"voice"`
	// Limits replaces the bot's own limits; an empty one is as for all bots.
	Limits *BotLimits `json:"limits,omitempty"`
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
