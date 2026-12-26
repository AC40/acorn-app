package app

import (
	"context"
	"slices"
	"strings"

	"acorn/internal/agents"
	"acorn/internal/domain"
	"acorn/internal/runtime"
	"acorn/internal/sites"
)

// newSites keeps bots to the websites the user chose (package sites). The
// engine asks for more of them.
func (a *App) newSites() *sites.Service {
	o := a.Opts
	return sites.New(sites.Config{Store: a.Store, DataDir: o.DataDir, Sandbox: a.Sandbox, Log: o.Log,
		Acorn: strings.TrimPrefix(o.BaseURL, "http://"), Brain: a.brainHosts,
		Blocked: func(botID, host string) {
			if domain.SiteMatch(agents.SideHosts(), host) {
				return
			}
			known := true
			if bot, err := a.Store.Bot(context.Background(), botID); err == nil {
				_, known = a.brainHosts(context.Background(), bot)
			}
			a.Engine.SiteBlocked(botID, host, known)
		}})
}

// siteGate is package sites for the engine, with the one change of the list
// that a card makes.
type siteGate struct {
	*sites.Service
	a *App
}

func (g siteGate) Allow(ctx context.Context, botID, host string) error {
	return g.a.Bots.AllowSite(ctx, botID, host)
}

// brainHosts are the addresses of the agents a bot can run on: its brain and
// the one that stands in for it. The models of an API key are called by the
// server, not by the bot.
func (a *App) brainHosts(ctx context.Context, bot domain.Bot) ([]string, bool) {
	brains := []domain.Brain{bot.Brain}
	if f := a.Engine.FallbackOf(ctx, bot); f != nil {
		brains = append(brains, *f)
	}
	var out []string
	known := true
	for _, b := range brains {
		if b.Kind != runtime.BrainACP {
			continue
		}
		hosts, ok := agents.BrainHosts(b.AgentID)
		out, known = append(out, hosts...), known && ok
	}
	slices.Sort(out)
	return slices.Compact(out), known
}
