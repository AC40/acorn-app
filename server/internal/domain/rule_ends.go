package domain

import "time"

type RuleEnd string

const (
	EndHour  RuleEnd = "hour"
	EndToday RuleEnd = "today"
	EndTask  RuleEnd = "task"
	EndNever RuleEnd = "always"
)

type RuleEndChoice struct {
	ID    RuleEnd `json:"id"`
	Title string  `json:"title"`
}

type RuleEnds struct {
	From   time.Time  `json:"from"`
	At     *time.Time `json:"at,omitempty"`
	TaskID string     `json:"taskId,omitempty"`
	TurnID string     `json:"turnId,omitempty"`
}
