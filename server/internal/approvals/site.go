package approvals

import (
	"slices"

	"acorn/internal/domain"
)

// KindSite asks for a website that is not on the list of the bot. A yes puts
// it there, so the card has one yes and no rule comes of it.
const KindSite = "site"

// SiteRequest is the card for host.
func SiteRequest(botID, turnID, host, reason string) Request {
	return Request{BotID: botID, TurnID: turnID, Kind: KindSite, Tool: "site_allow", Title: "Allow " + host,
		Input: domain.MustJSON(map[string]string{"host": host}), Preview: host, Reason: reason,
		Because: &domain.ApprovalBecause{Kind: domain.BecauseTool, Text: "It is not on the list of websites of this bot."},
		Options: []domain.ApprovalOption{
			{ID: domain.DecisionAllowOnce, Name: "Allow " + host, Kind: domain.DecisionAllowOnce},
			{ID: domain.DecisionDeny, Name: "Deny", Kind: domain.DecisionDeny},
		}}
}

// Lasts reports whether a single yes stays: the website is on the list of the
// bot from then on, the value in the vault, or a routine runs the command or
// starts from the event again and again.
func Lasts(r domain.ApprovalRequest) bool {
	return r.Kind == KindSite || r.Server == "acorn" && slices.Contains([]string{"secret_keep", "routine_watch_command", "routine_event"}, r.Tool)
}
