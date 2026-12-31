package domain

import (
	"time"

	"acorn/internal/runtime"
)

type TurnTrigger string

const (
	TurnByUser        TurnTrigger = "user"
	TurnByBot         TurnTrigger = "bot"
	TurnByRoutine     TurnTrigger = "routine"
	TurnBySystem      TurnTrigger = "system"
	TurnByGroup       TurnTrigger = "group"
	TurnByTask        TurnTrigger = "task"
	TurnByTaskResults TurnTrigger = "task_results"
)

type TurnStatus string

const (
	TurnRunning   TurnStatus = "running"
	TurnCompleted TurnStatus = "completed"
	TurnCancelled TurnStatus = "cancelled"
	TurnError     TurnStatus = "error"
)

type Turn struct {
	ID          string
	ThreadID    string
	BotID       string
	Trigger     TurnTrigger
	Status      TurnStatus
	Brain       Brain
	InputItemID string
	StartedAt   time.Time
	FinishedAt  *time.Time
	Error       string
}

type RuntimeSession struct {
	BotID     string
	Harness   string
	Brain     Brain
	SessionID string
	CostUSD   float64 `json:",omitempty"`
	UpdatedAt time.Time
}

const (
	CauseSignedOut    = runtime.CauseSignedOut
	CauseKey          = runtime.CauseKey
	CauseLimit        = runtime.CauseLimit
	CauseSpending     = "spending"
	CauseModel        = runtime.CauseModel
	CauseNotInstalled = "not_installed"
	CauseDown         = runtime.CauseDown
	CauseInterrupted  = "interrupted"
	CauseUnknown      = "unknown"
)

const (
	RecoveryOpen    = "open"
	RecoveryWaiting = "waiting"
	RecoveryQueued  = "queued"
	RecoveryResumed = "resumed"
)

type Recovery struct {
	Cause    string         `json:"cause"`
	State    string         `json:"state"`
	CanRetry bool           `json:"canRetry"`
	BotID    string         `json:"botId,omitempty"`
	Brain    Brain          `json:"brain"`
	Source   BrainSource    `json:"source"`
	Turns    []string       `json:"turns"`
	Ran      int            `json:"ran"`
	Actions  []string       `json:"actions,omitempty"`
	Unclear  []string       `json:"unclear,omitempty"`
	ResetsAt *time.Time     `json:"resetsAt,omitempty"`
	ResumeAt *time.Time     `json:"resumeAt,omitempty"`
	Note     string         `json:"note,omitempty"`
	Routine  *AnswerRoutine `json:"routine,omitempty"`
	Spending *SpendingStop  `json:"spending,omitempty"`
}

type SpendingStop struct {
	LimitUSD float64   `json:"limitUsd"`
	SpentUSD float64   `json:"spentUsd"`
	ForAll   bool      `json:"forAll"`
	ResetsAt time.Time `json:"resetsAt"`
	Fallback *Brain    `json:"fallback,omitempty"`
}

type BrainSource struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
	Name string `json:"name"`
}

const (
	FallbackDefault = "default"
	FallbackOff     = "off"
	FallbackOwn     = "own"
)

type Fallback struct {
	Mode  string `json:"mode"`
	Brain *Brain `json:"brain,omitempty"`
}

type FallbackNow struct {
	Brain Brain      `json:"brain"`
	Cause string     `json:"cause"`
	Until *time.Time `json:"until,omitempty"`
}

type TurnSettings struct {
	Fallback   *Brain `json:"fallback"`
	AutoResume bool   `json:"autoResume"`
}

type BotContext struct {
	UsedTokens   int       `json:"usedTokens"`
	WindowTokens int       `json:"windowTokens,omitempty"`
	At           time.Time `json:"at"`
}

type SideChat struct {
	ID        string    `json:"id"`
	BotID     string    `json:"botId"`
	ThreadID  string    `json:"threadId"`
	CreatedAt time.Time `json:"createdAt"`
	Status    BotStatus `json:"status"`
}

type SwitchPreview struct {
	LosesContext  bool `json:"losesContext"`
	Messages      int  `json:"messages"`
	Carried       int  `json:"carried"`
	ContextTokens int  `json:"contextTokens,omitempty"`
	LiveSummary   bool `json:"liveSummary"`
}
