package approvals

import (
	"slices"

	"acorn/internal/domain"
)

const KindSite = "site"

func SiteRequest(botID, turnID, host, reason string) Request {
	return Request{BotID: botID, TurnID: turnID, Kind: KindSite, Tool: "site_allow", Title: "Allow " + host,
		Input: domain.MustJSON(map[string]string{"host": host}), Preview: host, Reason: reason,
		Because: &domain.ApprovalBecause{Kind: domain.BecauseTool, Text: "It is not on the list of websites of this bot."},
		Options: []domain.ApprovalOption{
			{ID: domain.DecisionAllowOnce, Name: "Allow " + host, Kind: domain.DecisionAllowOnce},
			{ID: domain.DecisionDeny, Name: "Deny", Kind: domain.DecisionDeny},
		}}
}

var ToolsWithALastingYes = []string{"secret_keep", "routine_watch_command", "routine_event"}

func Lasts(r domain.ApprovalRequest) bool {
	return r.Kind == KindSite || r.Server == "acorn" && slices.Contains(ToolsWithALastingYes, r.Tool)
}
