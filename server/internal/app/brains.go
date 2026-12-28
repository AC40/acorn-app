package app

import (
	"context"
	"time"

	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/runtime"
)

func (a *App) brainConfig(c *engine.Config) {
	c.BrainReady = a.brainReady
	c.SmallBrain = a.smallBrain
	c.BrainVersion = func(b domain.Brain) string {
		if b.Kind != runtime.BrainACP {
			return ""
		}
		return a.AgentSvc.InstalledVersion(b.AgentID)
	}
	c.SourceName = a.brainName
	c.LimitReset = func(ctx context.Context, b domain.Brain) *time.Time {
		if b.Kind != runtime.BrainACP {
			return nil
		}
		return a.Limits.ResetOf(ctx, b.AgentID, b.Model)
	}
}

func (a *App) brainReady(ctx context.Context, b domain.Brain) bool {
	if b.Kind == runtime.BrainACP {
		info, err := a.AgentSvc.Get(ctx, b.AgentID)
		return err == nil && info.Installed && info.Auth != "required"
	}
	p, err := a.Store.Provider(ctx, b.Provider)
	return err == nil && p.Enabled && (len(p.KeySealed) > 0 || p.Kind == domain.ProviderOpenAICompatible) && domain.ProviderPurpose(p.Kind) == domain.PurposeBrain
}

func (a *App) brainBack(b domain.Brain) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	a.Engine.BrainBack(ctx, b)
}
