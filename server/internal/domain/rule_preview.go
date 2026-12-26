package domain

import "time"

// RulePreview is what a rule would have matched.
type RulePreview struct {
	// Days is how far back Acorn looked.
	Days int `json:"days"`
	// Matched counts all, Requests are the newest of them.
	Matched  int           `json:"matched"`
	Requests []PastRequest `json:"requests"`
	// Unclear counts requests that Acorn did not keep in full, so that nobody
	// can say whether the rule matches.
	Unclear int `json:"unclear"`
	// Unlisted: the rule also covers reading or searching, and Acorn keeps no
	// list of that unless somebody was asked.
	Unlisted bool `json:"unlisted"`
}

// PastRequest is one of them, in short.
type PastRequest struct {
	ID      string    `json:"id"`
	At      time.Time `json:"at"`
	BotID   string    `json:"botId"`
	Kind    string    `json:"kind"`
	Server  string    `json:"server"`
	Tool    string    `json:"tool"`
	Title   string    `json:"title"`
	Summary string    `json:"summary"`
	Preview string    `json:"preview,omitempty"`
	// State is how it ended.
	State ApprovalState `json:"state"`
	// Asked: there was a card. Else a rule, the preset or the check decided.
	Asked bool `json:"asked"`
}
