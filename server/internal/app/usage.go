package app

import (
	"context"
	"net/http"
	"time"

	"acorn/internal/api"
	"acorn/internal/events"
	"acorn/internal/native"
	"acorn/internal/store"
	"acorn/internal/usage"
)

// newLimits builds the plan-limit readers for the signed-in agents and the
// configured API providers.
func (a *App) newLimits() *usage.LimitsService {
	client := &http.Client{Timeout: 15 * time.Second}
	l := usage.NewLimits(func(ctx context.Context) []usage.Source { return a.limitSources(ctx, client) }, a.Opts.Log)
	l.OnChange = func(ls []usage.Limits) { a.Bus.Publish(events.TypeUsageLimits, map[string]any{"providers": ls}) }
	l.MonthSpend = func(ctx context.Context) map[string]float64 {
		out := map[string]float64{}
		rep, err := a.Usage.Report(ctx, usage.Query{Range: usage.RangeMonth, GroupBy: []string{"provider"}})
		if err != nil {
			return out
		}
		for _, g := range rep.ByProvider {
			if g.Kind == "api" {
				out[g.ID] = g.CostUSD
			}
		}
		return out
	}
	a.Usage.Name = func(ctx context.Context, kind, id string) string {
		if kind == "api" {
			if p, err := a.Store.Provider(ctx, id); err == nil && usage.ProviderName(id) == id {
				return p.Name
			}
			return ""
		}
		if usage.AgentName(id) == id && a.AgentSvc != nil {
			return a.AgentSvc.DisplayName(ctx, id)
		}
		return ""
	}
	a.Usage.OnRecorded = func(r store.UsageRecord) {
		if r.BrainKind == "api" {
			l.Refresh(r.Provider)
		} else {
			l.Refresh(r.AgentID)
		}
	}
	return l
}

func (a *App) limitSources(ctx context.Context, client *http.Client) []usage.Source {
	var out []usage.Source
	if a.AgentSvc != nil {
		list, _ := a.AgentSvc.List(ctx)
		home := a.AgentSvc.AgentHome()
		for _, ag := range list {
			if !ag.Installed || ag.Auth != "ok" {
				continue
			}
			src := usage.Source{ID: ag.ID, Name: usage.AgentName(ag.ID), Kind: "acp"}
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
			default:
				src.NotReported = src.Name + " does not report plan limits."
			}
			out = append(out, src)
		}
	}
	provs, _ := a.Store.Providers(ctx)
	for _, p := range provs {
		if len(p.KeySealed) == 0 || !p.Enabled || native.IsVoiceKind(p.Kind) {
			continue
		}
		src := usage.Source{ID: p.ID, Name: usage.ProviderName(p.ID), Kind: "api"}
		if src.Name == p.ID && p.Name != "" {
			src.Name = p.Name
		}
		if p.Kind == native.KindOpenRouter {
			id, base := p.ID, p.BaseURL
			src.Read = func(ctx context.Context) (usage.Limits, error) {
				key, err := a.Store.ProviderKey(ctx, id)
				if err != nil || key == "" {
					return usage.Limits{}, &usage.ReadError{Msg: "The OpenRouter key could not be read.", HintText: "Enter the key again in Settings › Agents and keys."}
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
