package domain

import (
	"encoding/json"
	"time"
)

type ApprovalState string

const (
	ApprovalPending   ApprovalState = "pending"
	ApprovalAllowed   ApprovalState = "allowed"
	ApprovalDenied    ApprovalState = "denied"
	ApprovalExpired   ApprovalState = "expired"
	ApprovalCancelled ApprovalState = "cancelled"
)

const (
	DecisionAllowOnce   = "allow_once"
	DecisionAllowAlways = "allow_always"
	DecisionDeny        = "deny"
	DecisionDenyAlways  = "deny_always"

	RiskLow    = "low"
	RiskMedium = "medium"
	RiskHigh   = "high"
)

type RuleAction string

const (
	ActionAllow RuleAction = "allow"
	ActionDeny  RuleAction = "deny"
	ActionAsk   RuleAction = "ask"
)

type ApprovalOption struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Kind string `json:"kind"`
}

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
	Answer    *string          `json:"answer,omitempty"`
	ExpiresAt *time.Time       `json:"expiresAt,omitempty"`
	Class     ToolClass        `json:"-"`
	ApprovalDetails
}

type RuleMatch struct {
	Kind    string `json:"kind,omitempty"`
	Server  string `json:"server,omitempty"`
	Tool    string `json:"tool,omitempty"`
	Pattern string `json:"pattern,omitempty"`
	Exact   bool   `json:"exact,omitempty"`
}

type ApprovalRule struct {
	ID          string     `json:"id"`
	BotID       *string    `json:"botId"`
	Match       RuleMatch  `json:"match"`
	Action      RuleAction `json:"action"`
	Description string     `json:"description"`
	CreatedAt   time.Time  `json:"createdAt"`
	Hits        int64      `json:"hits"`
	Ends        *RuleEnds  `json:"ends,omitempty"`
	EndedAt     *time.Time `json:"endedAt,omitempty"`
}

type ApprovalRuleInput struct {
	BotID       Optional[string] `json:"botId"`
	Match       *RuleMatch       `json:"match,omitempty"`
	Action      *RuleAction      `json:"action,omitempty"`
	Description *string          `json:"description,omitempty"`
	End         *RuleEnd         `json:"end,omitempty"`
}

type ApprovalDetails struct {
	Summary       string            `json:"summary,omitempty"`
	Reason        string            `json:"reason,omitempty"`
	Because       *ApprovalBecause  `json:"because,omitempty"`
	Warnings      []ApprovalWarning `json:"warnings,omitempty"`
	Changes       []ApprovalChange  `json:"changes,omitempty"`
	ShownInFull   *bool             `json:"shownInFull,omitempty"`
	RuleChoices   []RuleChoice      `json:"ruleChoices,omitempty"`
	EndChoices    []RuleEndChoice   `json:"endChoices,omitempty"`
	RuleEnd       RuleEnd           `json:"ruleEnd,omitempty"`
	Suggestion    *RuleSuggestion   `json:"suggestion,omitempty"`
	NoRule        string            `json:"noRule,omitempty"`
	Questions     []Question        `json:"questions,omitempty"`
	SecretRequest *SecretAsk        `json:"secretRequest,omitempty"`
	Editable      string            `json:"editable,omitempty"`
	Review        *ApprovalReview   `json:"review,omitempty"`
	Outside       []string          `json:"outside,omitempty"`

	Edited       json.RawMessage  `json:"edited,omitempty"`
	Edits        []ApprovalChange `json:"edits,omitempty"`
	Answers      []QuestionAnswer `json:"answers,omitempty"`
	Attachments  []AttachmentRef  `json:"attachments,omitempty"`
	AskedAgainAt *time.Time       `json:"askedAgainAt,omitempty"`
	OverruledBy  string           `json:"overruledBy,omitempty"`
}

const (
	BecauseRule    = "rule"
	BecausePreset  = "preset"
	BecauseTool    = "tool"
	BecauseOutside = "outside"
)

type ApprovalBecause struct {
	Kind   string `json:"kind"`
	Text   string `json:"text"`
	RuleID string `json:"ruleId,omitempty"`
	Preset Preset `json:"preset,omitempty"`
}

const (
	WarnIrreversible = "irreversible"
	WarnSends        = "sends"
	WarnCosts        = "costs"
	WarnLeaves       = "leaves"
	WarnSecret       = "secret"
	WarnAdmin        = "admin"
)

type ApprovalWarning struct {
	Kind string `json:"kind"`
	Text string `json:"text"`
}

type ApprovalChange struct {
	Label  string `json:"label"`
	Before string `json:"before"`
	After  string `json:"after"`
}

type RuleChoice struct {
	ID      string    `json:"id"`
	Title   string    `json:"title"`
	Detail  string    `json:"detail,omitempty"`
	Match   RuleMatch `json:"match"`
	Wide    bool      `json:"wide,omitempty"`
	AllBots bool      `json:"allBots,omitempty"`
}

type RuleScope struct {
	Choice  string  `json:"choice"`
	AllBots bool    `json:"allBots"`
	End     RuleEnd `json:"end,omitempty"`
}

type Question struct {
	ID       string           `json:"id"`
	Text     string           `json:"text"`
	Options  []ApprovalOption `json:"options"`
	Multiple bool             `json:"multiple"`
}

type QuestionAnswer struct {
	QuestionID string   `json:"questionId"`
	OptionIDs  []string `json:"optionIds,omitempty"`
	Text       string   `json:"text,omitempty"`
}

type SecretAsk struct {
	Name     string `json:"name"`
	Label    string `json:"label,omitempty"`
	URL      string `json:"url,omitempty"`
	Replaces bool   `json:"replaces,omitempty"`
}

type ApprovalSettings struct {
	WaitSeconds int64           `json:"waitSeconds"`
	EndChoices  []RuleEndChoice `json:"endChoices,omitempty"`
}
