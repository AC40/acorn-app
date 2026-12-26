package app

import (
	"context"
	"net/http"
	"time"

	"acorn/internal/api"
	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/native"
	"acorn/internal/runtime"
	"acorn/internal/store"
	"acorn/internal/usage"
)

// newLimits reads the plan limits of the brains in sources.
func (a *App) newLimits(sources func(context.Context) []usage.Source) *usage.LimitsService {
	return usage.NewLimits(usage.LimitsDeps{Log: a.Opts.Log, Sources: sources,
		OnChange:   func(ls []usage.Limits) { a.Bus.Publish(events.TypeUsageLimits, map[string]any{"providers": ls}) },
		MonthSpend: a.monthSpend})
}

// monthSpend is what each API provider cost since the month began.
func (a *App) monthSpend(ctx context.Context) map[string]float64 {
	out := map[string]float64{}
	rep, err := a.Usage.Report(ctx, usage.Query{Range: usage.RangeMonth})
	if err != nil {
		return out
	}
	for _, g := range rep.ByProvider {
		if g.Kind == runtime.BrainAPI {
			out[g.ID] = g.CostUSD
		}
	}
	return out
}

// brainName names an agent ("acp") or a provider ("api") that Acorn does not
// know by itself; "" for the others.
func (a *App) brainName(ctx context.Context, kind runtime.BrainKind, id string) string {
	if kind == runtime.BrainAPI {
		if p, err := a.Store.Provider(ctx, id); err == nil && usage.ProviderName(id) == id {
			return p.Name
		}
		return ""
	}
	if usage.AgentName(id) == id {
		return a.AgentSvc.DisplayName(ctx, id)
	}
	return ""
}

// recorded reads the limit of a brain again after it has worked.
func (a *App) recorded(r store.UsageRecord) {
	if r.BrainKind == runtime.BrainAPI {
		a.Limits.Refresh(r.Provider)
	} else {
		a.Limits.Refresh(r.AgentID)
	}
}

// limitSources are the signed-in agents and the configured API providers.
func (a *App) limitSources(ctx context.Context) []usage.Source {
	client := &http.Client{Timeout: 15 * time.Second}
	var out []usage.Source
	list := a.AgentSvc.List(ctx)
	home := a.AgentSvc.AgentHome()
	for _, ag := range list {
		if !ag.Installed || ag.Auth != "ok" {
			continue
		}
		src := usage.Source{ID: ag.ID, Name: usage.AgentName(ag.ID), Kind: runtime.BrainACP}
		if src.Name == ag.ID && ag.Name != "" {
			src.Name = ag.Name
		}
		switch ag.ID {
		case "claude-acp":
			r := &usage.ClaudeReader{Home: home, Client: client}
			src.Read = r.Read
		case "codex-acp":
			r := &usage.CodexReader{Home: home, Bin: a.AgentSvc.SiblingBin(ag.ID, "codex"), Env: a.AgentSvc.AgentEnv(ag.ID),
				Client: client, Version: api.Version}
			src.Read = r.Read
		case "antigravity-acp":
			if bin := a.AgentSvc.SiblingBin(ag.ID, "antigravity"); bin != "" {
				r := &usage.AntigravityReader{Home: home, Bin: bin, Env: a.AgentSvc.AgentEnv(ag.ID)}
				src.Read = r.Read
			}
		}
		if src.Read == nil {
			src.NotReported = src.Name + " does not report plan limits."
		}
		out = append(out, src)
	}
	provs, _ := a.Store.Providers(ctx)
	for _, p := range provs {
		if len(p.KeySealed) == 0 || !p.Enabled || domain.ProviderPurpose(p.Kind) == domain.PurposeVoice {
			continue
		}
		src := usage.Source{ID: p.ID, Name: usage.ProviderName(p.ID), Kind: runtime.BrainAPI}
		if src.Name == p.ID && p.Name != "" {
			src.Name = p.Name
		}
		if p.Kind == domain.ProviderOpenRouter {
			id, base := p.ID, p.BaseURL
			src.Read = func(ctx context.Context) (usage.Limits, error) {
				key, err := a.Store.ProviderKey(ctx, id)
				if err != nil || key == "" {
					return usage.Limits{}, &usage.ReadError{Msg: "The OpenRouter key could not be read.", HintText: "Enter the key again in Settings › Brains."}
				}
				r := &usage.OpenRouterReader{BaseURL: base, Key: key, Client: client}
				return r.Read(ctx)
			}
		} else {
			src.NotReported = "Balance not available: " + src.Name + " shows it only to admin keys."
		}
		out = append(out, src)
	}
	return out
}

// priceOfCall estimates what one call of an API brain cost.
func (a *App) priceOfCall(model string, u native.ChatUsage) (float64, bool) {
	usd, ok := a.Prices.EstimateCall(model, int64(max(0, u.InputTokens-u.CacheReadTokens-u.CacheWriteTokens)), int64(u.OutputTokens),
		int64(u.CacheReadTokens), int64(u.CacheWriteTokens))
	return usd + u.FeeUSD, ok || u.FeeUSD > 0
}
