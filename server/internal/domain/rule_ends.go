package domain

import "time"

// RuleEnd says how long a rule made by the user counts. An app that does not
// ask sends none, which is EndNever.
type RuleEnd string

const (
	EndHour  RuleEnd = "hour"
	EndToday RuleEnd = "today" // until midnight in the user's time zone
	EndTask  RuleEnd = "task"  // until the background task, or the answer in a chat, is done
	EndNever RuleEnd = "always"
)

// RuleEndChoice is one of the times the user can choose from.
type RuleEndChoice struct {
	ID    RuleEnd `json:"id"`
	Title string  `json:"title"`
}

// RuleEnds says when a rule stops to count. It has a time, a task or a turn.
// The time is a moment, not a clock time: another time zone does not move it.
type RuleEnds struct {
	// From is when the user chose the end. A clock that shows an earlier time
	// was set back, and then At says nothing.
	From time.Time  `json:"from"`
	At   *time.Time `json:"at,omitempty"`
	// TaskID and TurnID also limit the rule: it counts only for requests of
	// this background task, or of this one answer in a chat.
	TaskID string `json:"taskId,omitempty"`
	TurnID string `json:"turnId,omitempty"`
}
