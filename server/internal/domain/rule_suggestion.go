package domain

type RuleSuggestion struct {
	ID          string    `json:"id"`
	BotID       string    `json:"botId"`
	Choice      string    `json:"choice"`
	Title       string    `json:"title"`
	Description string    `json:"description"`
	Match       RuleMatch `json:"match"`
	Count       int       `json:"count"`
	Days        int       `json:"days"`
}
