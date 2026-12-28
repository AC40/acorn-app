package domain

import (
	"slices"
	"time"
)

type Preset string

const (
	PresetAutonomous Preset = "autonomous"
	PresetBalanced   Preset = "balanced"
	PresetCareful    Preset = "careful"
)

func (p Preset) Valid() bool {
	return p == PresetAutonomous || p == PresetBalanced || p == PresetCareful
}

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
	SecretIDs       []string       `json:"secretIds"`
	Status          BotStatus      `json:"status"`
	ThreadID        string         `json:"threadId"`
	CreatedAt       time.Time      `json:"createdAt"`
	UpdatedAt       time.Time      `json:"updatedAt"`
	UnreadCount     int            `json:"unreadCount"`
	LastReadSeq     int64          `json:"lastReadSeq"`
	LastItemPreview *string        `json:"lastItemPreview"`
	LastActivityAt  time.Time      `json:"lastActivityAt"`
	Fallback        *Fallback      `json:"fallback,omitempty"`
	FallbackNow     *FallbackNow   `json:"fallbackNow,omitempty"`
	Context         *BotContext    `json:"context,omitempty"`
	Voice           *BotVoice      `json:"voice,omitempty"`
	Limits          *BotLimits     `json:"limits,omitempty"`
}

type BotVoice struct {
	ID         string `json:"id,omitempty"`
	Name       string `json:"name,omitempty"`
	Provider   string `json:"provider,omitempty"`
	System     string `json:"system,omitempty"`
	SystemName string `json:"systemName,omitempty"`
}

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

func (g Group) Has(botID string) bool { return slices.Contains(g.MemberIDs, botID) }

type GroupStatus struct {
	State         BotState `json:"state"`
	BotID         *string  `json:"botId"`
	Detail        *string  `json:"detail"`
	Doing         string   `json:"doing,omitempty"`
	QueueLength   int      `json:"queueLength"`
	CurrentTurnID *string  `json:"currentTurnId"`
}

type GroupInput struct {
	Name       *string  `json:"name,omitempty"`
	MemberIDs  []string `json:"memberIds,omitempty"`
	MaxAnswers *int     `json:"maxAnswers,omitempty"`
}

const (
	GroupMinMembers        = 2
	GroupMaxMembers        = 10
	GroupDefaultMaxAnswers = 3
)

type BotPermissions struct {
	ManageBots  bool         `json:"manageBots"`
	UseComputer bool         `json:"useComputer"`
	Shell       bool         `json:"shell"`
	Network     bool         `json:"network"`
	MessageBots bool         `json:"messageBots"`
	Internet    InternetMode `json:"internet"`
	Sites       []string     `json:"sites,omitempty"`
}

type BotState string

const (
	StateIdle            BotState = "idle"
	StateThinking        BotState = "thinking"
	StateWorking         BotState = "working"
	StateWaitingApproval BotState = "waiting_approval"
	StateOffline         BotState = "offline"
	StateError           BotState = "error"
)

const (
	DoingReading  = "reading"
	DoingWriting  = "writing"
	DoingComputer = "computer"
)

type BotStatus struct {
	State         BotState    `json:"state"`
	Detail        *string     `json:"detail"`
	Doing         string      `json:"doing,omitempty"`
	QueueLength   int         `json:"queueLength"`
	CurrentTurnID *string     `json:"currentTurnId"`
	Queue         []string    `json:"queue"`
	CanSteer      bool        `json:"canSteer"`
	Beside        []BesideRun `json:"beside,omitempty"`
	Answers       []AnswerNow `json:"answers,omitempty"`
	Free          bool        `json:"free,omitempty"`
}

type AnswerNow struct {
	TurnID string   `json:"turnId"`
	State  BotState `json:"state"`
	Detail *string  `json:"detail"`
	Doing  string   `json:"doing,omitempty"`
}

type BotInput struct {
	Handle         *string            `json:"handle,omitempty"`
	Name           *string            `json:"name,omitempty"`
	Role           *string            `json:"role,omitempty"`
	Avatar         *Avatar            `json:"avatar,omitempty"`
	Instructions   *string            `json:"instructions,omitempty"`
	Brain          *Brain             `json:"brain,omitempty"`
	Permissions    *BotPermissions    `json:"permissions,omitempty"`
	ApprovalPreset *Preset            `json:"approvalPreset,omitempty"`
	ConnectionIDs  *[]string          `json:"connectionIds,omitempty"`
	SecretIDs      Optional[[]string] `json:"secretIds"`
	Fallback       *Fallback          `json:"fallback,omitempty"`
	Voice          Optional[BotVoice] `json:"voice"`
	Limits         *BotLimits         `json:"limits,omitempty"`
}

type BotTemplate struct {
	ID                string         `json:"id"`
	Name              string         `json:"name"`
	Role              string         `json:"role"`
	Instructions      string         `json:"instructions"`
	Avatar            Avatar         `json:"avatar"`
	Permissions       BotPermissions `json:"permissions"`
	SuggestedRoutines []RoutineInput `json:"suggestedRoutines"`
}
