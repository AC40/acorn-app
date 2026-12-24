package app

import (
	"context"

	"acorn/internal/acp"
	"acorn/internal/runtime"
)

// brainModels lists the model ids of a brain's agent or provider (nil when
// they cannot be read).
func (a *App) brainModels(ctx context.Context, b runtime.Brain) []string {
	var models []acp.ModelInfo
	switch {
	case b.Kind == "acp" && a.AgentSvc != nil:
		models, _ = a.AgentSvc.Models(ctx, b.AgentID, false)
	case b.Kind == "api" && a.ProviderSvc != nil:
		models, _ = a.ProviderSvc.Models(ctx, b.Provider, false)
	}
	ids := make([]string, len(models))
	for i, m := range models {
		ids[i] = m.ID
	}
	return ids
}
