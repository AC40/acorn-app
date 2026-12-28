package api_test

import (
	"context"
	"testing"

	"acorn/internal/domain"
	"acorn/internal/runtime"
	"acorn/internal/usage"
)

func TestUsageEndpoints(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	var bot domain.Bot
	h.do("POST", "/api/bots", map[string]any{"name": "Ada", "role": "r", "brain": map[string]any{"kind": "acp", "agentId": "fake"}}, 201, &bot)
	h.app.Usage.Record(context.Background(), usage.Event{BotID: bot.ID, BotName: bot.Name,
		Brain: runtime.Brain{Kind: "api", Provider: "openai", Model: "gpt-5"}, Usage: runtime.Usage{InputTokensWithCache: 1_000_000, OutputTokens: 100_000}})

	var rep usage.Report
	h.do("GET", "/api/usage?range=today", nil, 200, &rep)
	if rep.Totals.Turns != 1 || rep.Totals.CostUSD < 2.24 || rep.Totals.CostUSD > 2.26 || len(rep.Days) != 1 || len(rep.ByBot) != 1 || rep.ByBot[0].ID != bot.ID {
		t.Fatalf("report = %+v", rep)
	}
	h.do("GET", "/api/usage?range=30d&botId="+bot.Handle, nil, 200, &rep)
	if len(rep.Days) != 30 || len(rep.ByModel) != 1 || rep.ByModel[0].ID != "gpt-5" {
		t.Fatalf("one bot = %+v", rep)
	}
	h.do("GET", "/api/usage?range=year", nil, 400, nil)
	h.do("GET", "/api/usage?botId=nobody", nil, 404, nil)

	var lim struct {
		Providers []usage.Limits `json:"providers"`
	}
	h.do("GET", "/api/usage/limits", nil, 200, &lim)
	if lim.Providers == nil || len(lim.Providers) != 0 {
		t.Fatalf("limits = %+v", lim)
	}
}

func TestSpendingEndpoints(t *testing.T) {
	h := newHarness(t, nil)
	var bot domain.Bot
	h.do("POST", "/api/bots", map[string]any{"name": "Ada", "role": "r", "brain": map[string]any{"kind": "acp", "agentId": "fake"}}, 201, &bot)
	h.app.Usage.Record(context.Background(), usage.Event{BotID: bot.ID, BotName: bot.Name,
		Brain: runtime.Brain{Kind: "api", Provider: "openai", Model: "gpt-5"}, Usage: runtime.Usage{InputTokensWithCache: 1_000_000}})
	var got usage.Spending
	h.do("GET", "/api/usage/spending", nil, 200, &got)
	if got.LimitUSD != nil || got.SpentUSD < 1.24 || got.SpentUSD > 1.26 || got.ResetsAt.IsZero() {
		t.Fatalf("at first %+v", got)
	}
	h.do("PATCH", "/api/usage/spending", map[string]any{"limitUsd": 50}, 200, &got)
	h.do("PATCH", "/api/usage/spending", map[string]any{"botId": bot.Handle, "limitUsd": 5, "useFallback": true}, 200, &got)
	if got.LimitUSD == nil || *got.LimitUSD != 50 || len(got.Bots) != 1 || got.Bots[0].BotID != bot.ID || got.Bots[0].LimitUSD == nil || *got.Bots[0].LimitUSD != 5 || !got.Bots[0].UsesFallback {
		t.Fatalf("set %+v", got)
	}
	got = usage.Spending{}
	h.do("PATCH", "/api/usage/spending", map[string]any{"limitUsd": nil}, 200, &got)
	if got.LimitUSD != nil || got.Bots[0].LimitUSD == nil {
		t.Fatalf("off %+v", got)
	}
	h.do("PATCH", "/api/usage/spending", map[string]any{"limitUsd": 0}, 400, nil)
	h.do("PATCH", "/api/usage/spending", map[string]any{"botId": "nobody", "limitUsd": 5}, 404, nil)
}

func TestPriceSettings(t *testing.T) {
	h := newHarness(t, nil)
	var got struct {
		Refresh bool   `json:"refresh"`
		AsOf    string `json:"asOf"`
	}
	h.do("GET", "/api/usage/prices", nil, 200, &got)
	if !got.Refresh || got.AsOf == "" {
		t.Errorf("at first %+v", got)
	}
	h.do("PUT", "/api/usage/prices", map[string]any{"refresh": false}, 200, &got)
	if got.Refresh || h.app.Usage.PriceRefresh(t.Context()) {
		t.Errorf("turned off %+v", got)
	}
	h.do("PUT", "/api/usage/prices", map[string]any{"refresh": true}, 200, &got)
	if !got.Refresh {
		t.Errorf("turned on %+v", got)
	}
}

func TestUsageOfABotThatCannotBeReadIsAFault(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	b := h.createBot("Ada", nil)
	if _, err := h.app.Store.DB().Exec(`ALTER TABLE bots RENAME TO bots_away`); err != nil {
		t.Fatal(err)
	}
	h.do("GET", "/api/usage?botId="+b.ID, nil, 500, nil)
}
