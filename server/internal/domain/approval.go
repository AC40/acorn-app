package domain

import (
	"encoding/json"
	"time"
)

// ApprovalState says what came of a request.
type ApprovalState string

const (
	ApprovalPending   ApprovalState = "pending"
	ApprovalAllowed   ApprovalState = "allowed"
	ApprovalDenied    ApprovalState = "denied"
	ApprovalExpired   ApprovalState = "expired"
	ApprovalCancelled ApprovalState = "cancelled"
)

// Decisions and risks.
const (
	DecisionAllowOnce   = "allow_once"
	DecisionAllowAlways = "allow_always"
	DecisionDeny        = "deny"
	DecisionDenyAlways  = "deny_always"

	RiskLow    = "low"
	RiskMedium = "medium"
	RiskHigh   = "high"
)

// RuleAction is what a rule does with a tool call.
type RuleAction string

const (
	ActionAllow RuleAction = "allow"
	ActionDeny  RuleAction = "deny"
	ActionAsk   RuleAction = "ask"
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
	State     ApprovalState    `json:"state"`
	DecidedBy *string          `json:"decidedBy"`
	RuleID    *string          `json:"ruleId"`
	CreatedAt time.Time        `json:"createdAt"`
	DecidedAt *time.Time       `json:"decidedAt"`
	// Answer is the chosen option id (for ask_user questions) or the note.
	Answer *string `json:"answer,omitempty"`
	// ExpiresAt is when the request ends without an answer (nil = it waits
	// until it is answered).
	ExpiresAt *time.Time `json:"expiresAt,omitempty"`
	// Class is that of the tool, for the rules and the cards of the server. It
	// is not in events: who needs it reads the request from the store.
	Class ToolClass `json:"-"`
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
	ID          string     `json:"id"`
	BotID       *string    `json:"botId"`
	Match       RuleMatch  `json:"match"`
	Action      RuleAction `json:"action"`
	Description string     `json:"description"`
	CreatedAt   time.Time  `json:"createdAt"`
	Hits        int64      `json:"hits"`
	// Ends is nil for a rule that counts until it is deleted.
	Ends    *RuleEnds  `json:"ends,omitempty"`
	EndedAt *time.Time `json:"endedAt,omitempty"`
}

// ApprovalRuleInput creates or patches a rule.
type ApprovalRuleInput struct {
	BotID       Optional[string] `json:"botId"`
	Match       *RuleMatch       `json:"match,omitempty"`
	Action      *RuleAction      `json:"action,omitempty"`
	Description *string          `json:"description,omitempty"`
	// End is a new end, counted from now.
	End *RuleEnd `json:"end,omitempty"`
}

// ApprovalDetails is what a card shows besides the bare request. All of it
// is optional: old clients ignore it, old requests do not have it. It is
// stored as one JSON column and never holds a secret value.
type ApprovalDetails struct {
	// Summary finishes the sentence "<Bot> wants to …".
	Summary string `json:"summary,omitempty"`
	// Reason is why, in the bot's own words.
	Reason string `json:"reason,omitempty"`
	// Because says why the user is asked at all.
	Because *ApprovalBecause `json:"because,omitempty"`
	// Warnings are what the action does that the user may regret.
	Warnings []ApprovalWarning `json:"warnings,omitempty"`
	// Changes are the fields the action changes, before and after.
	Changes []ApprovalChange `json:"changes,omitempty"`
	// RuleChoices are the rules "Always allow" can make, narrow to wide.
	RuleChoices []RuleChoice `json:"ruleChoices,omitempty"`
	// EndChoices are how long such a rule may count.
	EndChoices []RuleEndChoice `json:"endChoices,omitempty"`
	// RuleEnd is the end the user chose for the rule they made here.
	RuleEnd RuleEnd `json:"ruleEnd,omitempty"`
	// Suggestion offers a rule because the user allowed this so often.
	Suggestion *RuleSuggestion `json:"suggestion,omitempty"`
	// NoRule says why "Always allow" cannot make a rule.
	NoRule string `json:"noRule,omitempty"`
	// Questions of ask_user, when there are several or several choices.
	Questions []Question `json:"questions,omitempty"`
	// SecretRequest is what secret_request asks for.
	SecretRequest *SecretAsk `json:"secretRequest,omitempty"`
	// Editable is "email" when the user may change the mail on the card.
	Editable string `json:"editable,omitempty"`
	// Review is what the reviewer said about it (internal/approvals/reviewer.go).
	Review *ApprovalReview `json:"review,omitempty"`
	// Outside are the sources of other people the bot had read before.
	Outside []string `json:"outside,omitempty"`

	// What the person did.
	Edited       json.RawMessage  `json:"edited,omitempty"` // the input as changed on the card
	Edits        []ApprovalChange `json:"edits,omitempty"`
	Answers      []QuestionAnswer `json:"answers,omitempty"`
	Attachments  []AttachmentRef  `json:"attachments,omitempty"`
	AskedAgainAt *time.Time       `json:"askedAgainAt,omitempty"`
	// OverruledBy is who allowed what the reviewer had blocked.
	OverruledBy string `json:"overruledBy,omitempty"`
}

// What made Acorn ask.
const (
	BecauseRule    = "rule"    // a rule of the user (RuleID)
	BecausePreset  = "preset"  // the bot's preset (Preset)
	BecauseTool    = "tool"    // this tool asks in every preset
	BecauseOutside = "outside" // the bot has read text of other people in this turn
)

// ApprovalBecause says why a request was not decided without a person.
type ApprovalBecause struct {
	Kind   string `json:"kind"`
	Text   string `json:"text"`
	RuleID string `json:"ruleId,omitempty"`
	Preset Preset `json:"preset,omitempty"`
}

// Warning kinds.
const (
	WarnIrreversible = "irreversible"
	WarnSends        = "sends"
	WarnCosts        = "costs"
	WarnLeaves       = "leaves"
	WarnSecret       = "secret"
	WarnAdmin        = "admin"
)

// ApprovalWarning is one specific warning ("Sends to 3 people").
type ApprovalWarning struct {
	Kind string `json:"kind"`
	Text string `json:"text"`
}

// ApprovalChange is one field before and after.
type ApprovalChange struct {
	Label  string `json:"label"`
	Before string `json:"before"`
	After  string `json:"after"`
}

// RuleChoice is one rule that "Always allow" (or "Always deny") can make.
// Clients send back only its ID: the server never takes a match from a card.
type RuleChoice struct {
	ID     string    `json:"id"`
	Title  string    `json:"title"`
	Detail string    `json:"detail,omitempty"`
	Match  RuleMatch `json:"match"`
	// Wide marks a choice that covers much more than this one request.
	Wide bool `json:"wide,omitempty"`
	// AllBots says that the rule may also be made for all bots.
	AllBots bool `json:"allBots,omitempty"`
}

// RuleScope is the choice the user made for an "always" decision.
type RuleScope struct {
	Choice  string  `json:"choice"`
	AllBots bool    `json:"allBots"`
	End     RuleEnd `json:"end,omitempty"`
}

// Question is one question of ask_user.
type Question struct {
	ID       string           `json:"id"`
	Text     string           `json:"text"`
	Options  []ApprovalOption `json:"options"`
	Multiple bool             `json:"multiple"`
}

// QuestionAnswer is the user's answer to one question.
type QuestionAnswer struct {
	QuestionID string   `json:"questionId"`
	OptionIDs  []string `json:"optionIds,omitempty"`
	Text       string   `json:"text,omitempty"`
}

// SecretAsk is a secret a bot needs. The value goes to the vault through
// its own endpoint; it is never part of a request, an item or an event.
type SecretAsk struct {
	Name     string `json:"name"`
	Label    string `json:"label,omitempty"`
	URL      string `json:"url,omitempty"` // where the user finds the value
	Replaces bool   `json:"replaces,omitempty"`
}

// ApprovalSettings are the user's settings for all approval cards.
type ApprovalSettings struct {
	// WaitSeconds is how long a card waits; 0 = until it is answered.
	WaitSeconds int64 `json:"waitSeconds"`
	// EndChoices are the ends a rule can get in the rule editor (read only).
	EndChoices []RuleEndChoice `json:"endChoices,omitempty"`
}
