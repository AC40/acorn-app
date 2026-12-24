package app

import (
	"context"
	"time"

	"acorn/internal/domain"
	"acorn/internal/engine"
	"acorn/internal/native"
)

// brainConfig tells the engine what the user set up: which brains work, what
// they are called, and when a used-up plan starts again.
func (a *App) brainConfig(c *engine.Config) {
	c.BrainReady = a.brainReady
	c.BrainVersion = func(b domain.Brain) string {
		if b.Kind != "acp" || a.AgentSvc == nil {
			return ""
		}
		return a.AgentSvc.InstalledVersion(b.AgentID)
	}
	c.SourceName = func(ctx context.Context, kind, id string) string {
		if a.Usage.Name == nil {
			return ""
		}
		return a.Usage.Name(ctx, kind, id)
	}
	c.LimitReset = func(ctx context.Context, b domain.Brain) *time.Time {
		if b.Kind != "acp" || a.Limits == nil {
			return nil // credit of an API key has no reset
		}
		return a.Limits.ResetOf(ctx, b.AgentID, b.Model)
	}
}

func (a *App) brainReady(ctx context.Context, b domain.Brain) bool {
	if b.Kind == "acp" {
		if a.AgentSvc == nil {
			return true
		}
		info, err := a.AgentSvc.Get(ctx, b.AgentID)
		return err == nil && info.Installed && info.Auth != "required"
	}
	p, err := a.Store.Provider(ctx, b.Provider)
	return err == nil && p.Enabled && (len(p.KeySealed) > 0 || p.Kind == native.KindOpenAICompatible) && !native.IsVoiceKind(p.Kind)
}

// brainBack: the user signed in to an agent or changed a provider.
func (a *App) brainBack(kind, id string) {
	if a.Engine == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	a.Engine.BrainBack(ctx, kind, id)
}
