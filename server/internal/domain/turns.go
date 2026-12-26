package domain

import (
	"time"

	"acorn/internal/runtime"
)

// TurnTrigger says what made a turn start.
type TurnTrigger string

const (
	TurnByUser        TurnTrigger = "user"
	TurnByBot         TurnTrigger = "bot"
	TurnByRoutine     TurnTrigger = "routine"
	TurnBySystem      TurnTrigger = "system"
	TurnByGroup       TurnTrigger = "group"        // a member's turn in a group chat
	TurnByTask        TurnTrigger = "task"         // the work of a task, in its own thread
	TurnByTaskResults TurnTrigger = "task_results" // the owner reads what its tasks found
)

// TurnStatus is what came of a turn.
type TurnStatus string

const (
	TurnRunning   TurnStatus = "running"
	TurnCompleted TurnStatus = "completed"
	TurnCancelled TurnStatus = "cancelled"
	TurnError     TurnStatus = "error"
)

// Turn is one run of the brain.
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

// Causes of a turn that failed (Recovery.Cause). Some of them come from the
// brain itself (runtime.CauseError).
const (
	CauseSignedOut    = "signed_out"       // the agent needs a sign-in
	CauseKey          = runtime.CauseKey   // the API key is missing or was rejected
	CauseLimit        = runtime.CauseLimit // the plan or credit is used up
	CauseSpending     = "spending"         // the user's own spending limit is reached
	CauseModel        = runtime.CauseModel // the provider does not know the model
	CauseNotInstalled = "not_installed"    // the agent is not on the server
	CauseDown         = runtime.CauseDown  // the service or the agent did not answer
	CauseInterrupted  = "interrupted"      // the server restarted
	CauseUnknown      = "unknown"
)

// States of a Recovery.
const (
	RecoveryOpen    = "open"    // nothing is planned; the user may try again
	RecoveryWaiting = "waiting" // goes on by itself at ResumeAt
	RecoveryQueued  = "queued"  // goes on after the running work
	RecoveryResumed = "resumed" // a later turn took the work up
)

// Recovery says what can be done about a turn that failed or was cut off
// (ErrorData.Recovery).
type Recovery struct {
	Cause string `json:"cause"`
	State string `json:"state"`
	// CanRetry says that POST /api/items/{id}/retry works for this item.
	CanRetry bool `json:"canRetry"`
	// BotID is whose brain it is: in a group's thread the member's.
	BotID string `json:"botId,omitempty"`
	// Brain is what failed; Source is the agent or provider behind it.
	Brain  Brain       `json:"brain"`
	Source BrainSource `json:"source"`
	// Turns are the turns that worked on this so far, the last one last.
	Turns []string `json:"turns"`
	// Ran counts the actions with an effect that had already run, Actions
	// names the last few of them. Unclear names actions that were running
	// when the turn ended: nobody knows whether they took effect.
	Ran     int      `json:"ran"`
	Actions []string `json:"actions,omitempty"`
	Unclear []string `json:"unclear,omitempty"`
	// ResetsAt is when the limit starts again, when known. ResumeAt is set
	// while the work waits to go on by itself.
	ResetsAt *time.Time `json:"resetsAt,omitempty"`
	ResumeAt *time.Time `json:"resumeAt,omitempty"`
	// Note says why no fallback brain took over, when one was wanted.
	Note string `json:"note,omitempty"`
	// Routine is set when the turn was a run of a routine.
	Routine *AnswerRoutine `json:"routine,omitempty"`
	// Spending is set for the cause "spending".
	Spending *SpendingStop `json:"spending,omitempty"`
}

// SpendingStop is the limit that stopped a turn.
type SpendingStop struct {
	LimitUSD float64 `json:"limitUsd"`
	SpentUSD float64 `json:"spentUsd"`
	// ForAll: the limit for all bots together, not the bot's own.
	ForAll   bool      `json:"forAll"`
	ResetsAt time.Time `json:"resetsAt"`
	// Fallback is the bot's fallback brain, when it could go on with that
	// without paying (a subscription).
	Fallback *Brain `json:"fallback,omitempty"`
}

// BrainSource is the agent or API provider of a brain, with its name.
type BrainSource struct {
	Kind string `json:"kind"` // agent | provider
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Fallback modes of a bot.
const (
	FallbackDefault = "default" // the server's fallback brain
	FallbackOff     = "off"
	FallbackOwn     = "own" // Fallback.Brain
)

// Fallback is the brain that takes over when a bot's own one cannot work.
type Fallback struct {
	Mode  string `json:"mode"`
	Brain *Brain `json:"brain,omitempty"`
}

// FallbackNow says that a bot answers with its fallback brain now.
type FallbackNow struct {
	Brain Brain  `json:"brain"`
	Cause string `json:"cause"`
	// Until is when the bot tries its own brain again, when known.
	Until *time.Time `json:"until,omitempty"`
}

// TurnSettings are the server-wide settings for turns that fail.
type TurnSettings struct {
	// Fallback is the brain for bots whose fallback mode is "default".
	// Nil = none.
	Fallback *Brain `json:"fallback"`
	// AutoResume: work that a limit stopped goes on by itself at the reset.
	AutoResume bool `json:"autoResume"`
}

// BotContext is how full the session of a bot's chat is. It is left out
// when the brain does not say.
type BotContext struct {
	UsedTokens int `json:"usedTokens"`
	// WindowTokens is the size of the model's context; 0 = not known.
	WindowTokens int       `json:"windowTokens,omitempty"`
	At           time.Time `json:"at"`
}

// SideChat is a side question: a short talk next to a bot's chat, with a
// thread and a session of its own.
type SideChat struct {
	ID        string    `json:"id"`
	BotID     string    `json:"botId"`
	ThreadID  string    `json:"threadId"`
	CreatedAt time.Time `json:"createdAt"`
	Status    BotStatus `json:"status"`
}

// SwitchPreview says what a change of the brain does to the session.
type SwitchPreview struct {
	// LosesContext: the new brain starts a new session and gets a summary
	// and the latest messages instead of the whole conversation.
	LosesContext bool `json:"losesContext"`
	// Messages is how many messages the session holds now, Carried how many
	// of them go over word for word.
	Messages int `json:"messages"`
	Carried  int `json:"carried"`
	// ContextTokens is the size of the session that ends, 0 = not known.
	ContextTokens int `json:"contextTokens,omitempty"`
	// LiveSummary: the old brain writes the summary itself. Otherwise it is
	// made from the transcript.
	LiveSummary bool `json:"liveSummary"`
}
