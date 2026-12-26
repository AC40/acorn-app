package engine

import (
	"context"
	"encoding/json"
	"errors"

	"acorn/internal/domain"
)

// Small states of the engine are kept as JSON in the settings, so that a
// restart does not lose them. A failure is logged and the work goes on: none
// of them is worth stopping a turn.

// loadState reads a state; ok is false when there is none.
func loadState[T any](ctx context.Context, e *Engine, key string) (v T, ok bool) {
	raw, err := e.Store.Setting(ctx, key)
	if err == nil && raw == "" {
		return v, false
	}
	if err == nil {
		err = json.Unmarshal([]byte(raw), &v)
	}
	if err != nil {
		// A chat that was closed meanwhile is no fault of the store.
		if !errors.Is(err, context.Canceled) {
			e.Log.Error("engine: read a state", "key", key, "err", err)
		}
		return *new(T), false
	}
	return v, true
}

func (e *Engine) saveState(ctx context.Context, key string, v any) {
	if err := e.Store.SetSetting(ctx, key, string(domain.MustJSON(v))); err != nil {
		e.Log.Error("engine: save a state", "key", key, "err", err)
	}
}

func (e *Engine) dropState(ctx context.Context, key string) {
	if err := e.Store.DeleteSetting(ctx, key); err != nil {
		e.Log.Error("engine: delete a state", "key", key, "err", err)
	}
}
