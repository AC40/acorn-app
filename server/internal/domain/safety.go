package domain

import (
	"encoding/json"
	"strings"
	"time"
)

const (
	ReviewOff     = "off"
	ReviewSuggest = "suggest"
	ReviewDecide  = "decide"
)

const (
	ReviewAllow = "allow"
	ReviewAsk   = "ask"
	ReviewDeny  = "deny"
)

const DecidedByReviewer = "Safety check"

type SafetySettings struct {
	Review string `json:"review"`
	Strict bool   `json:"strict"`
	Brain  *Brain `json:"brain"`
}

type ApprovalReview struct {
	Decision string `json:"decision"`
	Reason   string `json:"reason"`
	Model    string `json:"model,omitempty"`
	Ms       int64  `json:"ms,omitempty"`
	Failed   bool   `json:"failed,omitempty"`
}

type OutsideMark struct {
	Session        Session
	BotID          string
	TurnID         string
	Kind           string
	Senders        []string
	UntrustedLabel string
	At             time.Time
}

func (m OutsideMark) DisplayName() string {
	if len(m.Senders) > 0 {
		return Truncate(MailFromAddresses(m.Senders), 80)
	}
	return m.UntrustedLabel
}

func MailFromAddresses(addresses []string) string {
	return "Email from " + strings.Join(addresses, ", ")
}

const (
	ByRule   = "rule"
	ByPreset = "preset"
	ByReview = "review"
)

type AutoDecision struct {
	ID        string          `json:"id"`
	At        time.Time       `json:"at"`
	BotID     string          `json:"botId"`
	ThreadID  string          `json:"threadId"`
	TurnID    string          `json:"turnId"`
	Kind      string          `json:"kind"`
	Server    string          `json:"server"`
	Tool      string          `json:"tool"`
	Class     ToolClass       `json:"-"`
	Title     string          `json:"title"`
	Summary   string          `json:"summary"`
	Preview   *string         `json:"preview"`
	Input     json.RawMessage `json:"input"`
	Risk      string          `json:"risk"`
	Decision  RuleAction      `json:"decision"`
	By        string          `json:"by"`
	RuleID    *string         `json:"ruleId"`
	Reason    string          `json:"reason"`
	Outside   []string        `json:"outside"`
	RequestID *string         `json:"requestId"`
	ItemID    *string         `json:"itemId"`
	Overruled bool            `json:"overruled"`
	MadeRule  *string         `json:"madeRule"`

	RuleChoices []RuleChoice    `json:"ruleChoices,omitempty"`
	NoRule      string          `json:"noRule,omitempty"`
	EndChoices  []RuleEndChoice `json:"endChoices,omitempty"`
}

type AutoDecisionFilter struct {
	BotID, By, Query string
	Decision         RuleAction
	Before           *time.Time
	BeforeID         string
	Limit            int
}
