package acorntools

import (
	"context"
	"errors"

	"acorn/internal/domain"
	"acorn/internal/tools"
	"acorn/internal/usage"
)

func (p *Provider) usageTools(bot domain.Bot) []tools.Tool {
	type args struct {
		Range  string `json:"range"`
		Scope  string `json:"scope"`
		Limits *bool  `json:"limits"`
	}
	return []tools.Tool{{
		Name: "read_usage", Kind: "acorn", Annotations: readOnly(),
		Description: "Read how many tokens the bots used and what API keys cost, and how much of each subscription plan (Claude, Codex) is left with its reset time. Use it when the user asks about usage, cost, spend, limits or quota. Costs of API keys are estimated from list prices unless the provider reported them; agents on a subscription show tokens and plan limits, not money.",
		InputSchema: obj(map[string]any{
			"range":  enum("Time range in the user's time zone (default 7d).", usage.RangeToday, usage.Range7d, usage.Range30d, usage.RangeMonth),
			"scope":  enum("all = every bot (default); me = only you.", "all", "me"),
			"limits": boolean("Also read plan limits and balances (default true)."),
		}),
		Handler: handler(func(ctx context.Context, call tools.Call, a args) (tools.Result, error) {
			q := usage.Query{Range: a.Range, GroupBy: []string{"bot", "model", "provider", "routine"}}
			if a.Scope == "me" {
				q.BotID = bot.ID
			}
			rep, err := p.Usage.Report(ctx, q)
			if errors.Is(err, usage.ErrBadRange) {
				return tools.Error("range is today, 7d, 30d or month."), nil
			}
			if err != nil {
				return tools.Result{}, err
			}
			out := map[string]any{
				"range": rep.Range, "from": rep.From, "to": rep.To, "timeZone": rep.TimeZone,
				"totals": rep.Totals, "byBot": top(rep.ByBot), "byModel": top(rep.ByModel),
				"byProvider": top(rep.ByProvider), "byRoutine": top(rep.ByRoutine),
				"notes": "costUsd = API keys (estimated at list prices of " + usage.PricesAsOf + " unless reported by the provider); agentCostUsd = what subscription agents reported their use is worth at API prices, not billed. totalTokens includes cache reads.",
			}
			if p.Limits != nil && (a.Limits == nil || *a.Limits) {
				out["limits"] = p.Limits.All(ctx, false)
			}
			return jsonResult(out), nil
		}),
	}}
}

func top(g []usage.Group) []usage.Group {
	if len(g) > 8 {
		return g[:8]
	}
	return g
}
