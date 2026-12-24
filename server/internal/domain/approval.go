package domain

import (
	"encoding/json"
	"time"
)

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
	// NoRule says why "Always allow" cannot make a rule.
	NoRule string `json:"noRule,omitempty"`
	// Questions of ask_user, when there are several or several choices.
	Questions []Question `json:"questions,omitempty"`
	// SecretRequest is what secret_request asks for.
	SecretRequest *SecretAsk `json:"secretRequest,omitempty"`
	// Editable is "email" when the user may change the mail on the card.
	Editable string `json:"editable,omitempty"`
	// Review is what the reviewer said about it (internal/approvals/review.go).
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
	BecauseRule   = "rule"   // a rule of the user (RuleID)
	BecausePreset = "preset" // the bot's preset (Preset)
	BecauseTool   = "tool"   // this tool asks in every preset
)

// ApprovalBecause says why a request was not decided without a person.
type ApprovalBecause struct {
	Kind   string `json:"kind"`
	Text   string `json:"text"`
	RuleID string `json:"ruleId,omitempty"`
	Preset string `json:"preset,omitempty"`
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
	Choice  string `json:"choice"`
	AllBots bool   `json:"allBots"`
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
}
