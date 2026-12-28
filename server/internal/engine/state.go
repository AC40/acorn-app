package engine

import (
	"context"
	"encoding/json"
	"errors"

	"acorn/internal/domain"
)

func loadState[T any](ctx context.Context, e *Engine, key string) (v T, ok bool) {
	raw, err := e.Store.Setting(ctx, key)
	if err == nil && raw == "" {
		return v, false
	}
	if err == nil {
		err = json.Unmarshal([]byte(raw), &v)
	}
	if err != nil {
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
