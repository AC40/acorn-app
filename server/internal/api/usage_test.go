package api_test

import (
	"context"
	"testing"

	"acorn/internal/domain"
	"acorn/internal/runtime"
	"acorn/internal/usage"
)

func TestUsageEndpoints(t *testing.T) {
	h := newHarness(t, nil)
	var bot domain.Bot
	h.do("POST", "/api/bots", map[string]any{"name": "Ada", "role": "r", "brain": map[string]any{"kind": "acp", "agentId": "fake"}}, 201, &bot)
	h.app.Usage.Record(context.Background(), usage.Event{BotID: bot.ID, BotName: bot.Name,
		Brain: runtime.Brain{Kind: "api", Provider: "openai", Model: "gpt-5"}, Usage: runtime.Usage{InputTokens: 1_000_000, OutputTokens: 100_000}})

	var rep usage.Report
	h.do("GET", "/api/usage?range=today", nil, 200, &rep)
	if rep.Totals.Turns != 1 || rep.Totals.CostUSD < 2.24 || rep.Totals.CostUSD > 2.26 || len(rep.Days) != 1 || len(rep.ByBot) != 1 || rep.ByBot[0].ID != bot.ID {
		t.Fatalf("report = %+v", rep)
	}
	h.do("GET", "/api/usage?range=30d&groupBy=model&botId="+bot.Handle, nil, 200, &rep)
	if len(rep.Days) != 0 || len(rep.ByBot) != 0 || len(rep.ByModel) != 1 || rep.ByModel[0].ID != "gpt-5" {
		t.Fatalf("grouped = %+v", rep)
	}
	h.do("GET", "/api/usage?range=year", nil, 400, nil)
	h.do("GET", "/api/usage?groupBy=color", nil, 400, nil)
	h.do("GET", "/api/usage?botId=nobody", nil, 404, nil)

	var lim struct {
		Providers []usage.Limits `json:"providers"`
	}
	h.do("GET", "/api/usage/limits", nil, 200, &lim)
	if lim.Providers == nil || len(lim.Providers) != 0 {
		t.Fatalf("limits = %+v", lim)
	}
}
