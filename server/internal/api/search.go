package api

import (
	"net/http"
	"slices"
	"strings"

	"acorn/internal/domain"
	"acorn/internal/httpx"
	"acorn/internal/store"
)

// search answers GET /api/search: message search across bots, or in one
// bot's thread.
func (s *Server) search(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	f := store.SearchFilter{Newest: q.Get("order") == "newest"}
	if id := strings.TrimSpace(q.Get("botId")); id != "" {
		b, err := s.Bots.Get(r.Context(), id)
		if err != nil {
			return toNotFound(err, "bot")
		}
		f.BotID = b.ID
	}
	if id := strings.TrimSpace(q.Get("groupId")); id != "" && f.BotID == "" {
		g, err := s.Store.Group(r.Context(), id)
		if err != nil {
			return toNotFound(err, "group")
		}
		f.GroupID = g.ID
	}
	if k := strings.TrimSpace(q.Get("kind")); k != "" {
		for _, part := range strings.Split(k, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			if !slices.Contains(store.SearchKinds(), part) {
				return invalidErr("kind must be one of " + strings.Join(store.SearchKinds(), ", "))
			}
			f.Kinds = append(f.Kinds, domain.ItemKind(part))
		}
	}
	before, err := queryInt(r, "before", 0, 0)
	if err != nil {
		return err
	}
	f.BeforeSeq = int64(before)
	if f.Limit, err = queryInt(r, "limit", 0, 0); err != nil {
		return err
	}
	text := q.Get("q")
	if len(text) > 500 {
		return invalidErr("the search text is too long")
	}
	hits, more, err := s.Store.SearchItems(r.Context(), text, f)
	if err != nil {
		return err
	}
	httpx.Write(w, 200, map[string]any{"hits": hits, "hasMore": more})
	return nil
}
