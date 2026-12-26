package domain

// RuleSuggestion offers a narrow allow rule for what the user allowed again
// and again. Acorn never makes the rule by itself.
type RuleSuggestion struct {
	ID    string `json:"id"`
	BotID string `json:"botId"`
	// Choice is the RuleChoice of the card that makes this rule.
	Choice string `json:"choice"`
	Title  string `json:"title"`
	// Description is what the rule would be called in the list of rules.
	Description string    `json:"description"`
	Match       RuleMatch `json:"match"`
	// Count is how often a person allowed it in the last Days days.
	Count int `json:"count"`
	Days  int `json:"days"`
}
