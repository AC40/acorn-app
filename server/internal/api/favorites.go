package api

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"

	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/httpx"
	"acorn/internal/runtime"
)

// Favorite models (docs/PROTOCOL.md, "Brains, agents, providers"). They are
// kept on the server, so that all devices show the same ones.

const (
	favoritesKey = "favorite_models"
	maxFavorites = 200
)

func (s *Server) favoriteModels(ctx context.Context) []domain.FavoriteModel {
	list := []domain.FavoriteModel{}
	if raw, err := s.Store.Setting(ctx, favoritesKey); err == nil && raw != "" {
		_ = json.Unmarshal([]byte(raw), &list)
	}
	return domain.NonNil(list)
}

// putFavoriteModel marks one model or takes the mark away. One at a time: two
// devices that change different models do not undo each other's change.
func (s *Server) putFavoriteModel(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		domain.FavoriteModel
		Favorite bool `json:"favorite"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	m := in.FavoriteModel
	switch {
	case m.Kind == runtime.BrainACP && m.AgentID != "":
		m.Provider = ""
	case m.Kind == runtime.BrainAPI && m.Provider != "":
		m.AgentID = ""
	default:
		return invalidErr("name an agent (kind acp, agentId) or a provider (kind api, provider)")
	}
	if m.Model == "" {
		return invalidErr("model is missing")
	}
	s.favoritesMu.Lock()
	defer s.favoritesMu.Unlock()
	list := s.favoriteModels(r.Context())
	has := slices.Contains(list, m)
	if has != in.Favorite {
		if in.Favorite {
			if len(list) >= maxFavorites {
				return httpx.Err(409, "too_many_favorites", "There are already 200 favorite models.", "Remove some first.")
			}
			list = append(list, m)
		} else {
			list = slices.DeleteFunc(list, func(x domain.FavoriteModel) bool { return x == m })
		}
		if err := s.Store.SetSetting(r.Context(), favoritesKey, string(domain.MustJSON(list))); err != nil {
			return err
		}
		s.Bus.Publish(events.TypeFavoriteModels, map[string]any{"favorites": list})
	}
	httpx.Write(w, 200, map[string]any{"favorites": list})
	return nil
}
