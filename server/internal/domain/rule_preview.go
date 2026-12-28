package domain

import "time"

type RulePreview struct {
	Days     int           `json:"days"`
	Matched  int           `json:"matched"`
	Requests []PastRequest `json:"requests"`
	Unclear  int           `json:"unclear"`
	Unlisted bool          `json:"unlisted"`
}

type PastRequest struct {
	ID      string        `json:"id"`
	At      time.Time     `json:"at"`
	BotID   string        `json:"botId"`
	Kind    string        `json:"kind"`
	Server  string        `json:"server"`
	Tool    string        `json:"tool"`
	Title   string        `json:"title"`
	Summary string        `json:"summary"`
	Preview string        `json:"preview,omitempty"`
	State   ApprovalState `json:"state"`
	Asked   bool          `json:"asked"`
}
