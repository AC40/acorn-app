package domain

import (
	"encoding/json"
	"strings"
	"time"
)

// How much the reviewer (a second, small model) may do.
const (
	ReviewOff     = "off"     // never asked
	ReviewSuggest = "suggest" // its opinion stands on the card, a person decides
	ReviewDecide  = "decide"  // it allows and blocks; it asks a person when it is not sure
)

// What the reviewer answers.
const (
	ReviewAllow = "allow"
	ReviewAsk   = "ask"
	ReviewDeny  = "deny"
)

// DecidedByReviewer is who decided a request that no person saw.
const DecidedByReviewer = "Safety check"

// SafetySettings are the user's settings for work nobody watches.
type SafetySettings struct {
	Review string `json:"review"`
	// Strict checks risky actions again once a bot has read outside text,
	// also when its preset or an autonomous bot would just do them.
	Strict bool `json:"strict"`
	// Brain runs the reviewer; nil = a small model of the bot's own brain.
	Brain *Brain `json:"brain"`
}

// ApprovalReview is what the reviewer said about a request.
type ApprovalReview struct {
	Decision string `json:"decision"`
	Reason   string `json:"reason"`
	Model    string `json:"model,omitempty"`
	Ms       int64  `json:"ms,omitempty"`
	// Failed: it gave no usable answer; Reason says why, a person is asked.
	Failed bool `json:"failed,omitempty"`
}

// OutsideMark notes that a session has text of other people in it.
type OutsideMark struct {
	Session Session
	BotID   string
	TurnID  string
	Kind    string
	// Senders are the addresses of those who wrote it, in small letters, for mail
	// that arrived. Who may do something because of a mail follows from these.
	Senders []string
	// Label is for people, when no senders are known. It can hold any words.
	Label string
	At    time.Time
}

// Name is the source as people read it, in one short line.
func (m OutsideMark) Name() string {
	if len(m.Senders) > 0 {
		return Truncate(MailFrom(m.Senders), 80)
	}
	return m.Label
}

// MailFrom names mails that arrived, for people. Only addresses are in it,
// because the name of a sender can be anything.
func MailFrom(senders []string) string { return "Email from " + strings.Join(senders, ", ") }

// Who made an automatic decision.
const (
	ByRule   = "rule"
	ByPreset = "preset"
	ByReview = "review"
)

// AutoDecision is one decision Acorn made without a person.
type AutoDecision struct {
	ID       string          `json:"id"`
	At       time.Time       `json:"at"`
	BotID    string          `json:"botId"`
	ThreadID string          `json:"threadId"`
	TurnID   string          `json:"turnId"`
	Kind     string          `json:"kind"`
	Server   string          `json:"server"`
	Tool     string          `json:"tool"`
	Class    ToolClass       `json:"-"`
	Title    string          `json:"title"`
	Summary  string          `json:"summary"`
	Preview  *string         `json:"preview"`
	Input    json.RawMessage `json:"input"`
	Risk     string          `json:"risk"`
	// Decision is allow or deny.
	Decision RuleAction `json:"decision"`
	By       string     `json:"by"`
	RuleID   *string    `json:"ruleId"`
	// Reason is the reviewer's sentence, or the name of the rule or preset.
	Reason string `json:"reason"`
	// Outside are the sources the bot had read by then.
	Outside []string `json:"outside"`
	// RequestID is the card in the thread, when there is one.
	RequestID *string `json:"requestId"`
	// ItemID is the thread item of that card.
	ItemID *string `json:"itemId"`
	// Overruled: the user allowed what was blocked.
	Overruled bool `json:"overruled"`
	// MadeRule is the rule the user made from this decision.
	MadeRule *string `json:"madeRule"`

	// Filled in for a single decision: the rules it can become.
	RuleChoices []RuleChoice    `json:"ruleChoices,omitempty"`
	NoRule      string          `json:"noRule,omitempty"`
	EndChoices  []RuleEndChoice `json:"endChoices,omitempty"`
}

// AutoDecisionFilter selects from the list.
type AutoDecisionFilter struct {
	BotID, By, Query string
	Decision         RuleAction
	Before           *time.Time
	BeforeID         string
	Limit            int
}
