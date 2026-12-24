package api

import (
	"net/http"
	"strconv"
	"strings"

	"acorn/internal/domain"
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
		known := map[string]bool{}
		for _, sk := range store.SearchKinds() {
			known[sk] = true
		}
		for _, part := range strings.Split(k, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			if !known[part] {
				return invalidErr("kind must be one of " + strings.Join(store.SearchKinds(), ", "))
			}
			f.Kinds = append(f.Kinds, part)
		}
	}
	if v := q.Get("before"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 0 {
			return invalidErr("before must be a seq number")
		}
		f.BeforeSeq = n
	}
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return invalidErr("limit must be a number")
		}
		f.Limit = n
	}
	text := q.Get("q")
	if len(text) > 500 {
		return invalidErr("the search text is too long")
	}
	hits, more, err := s.Store.SearchItems(r.Context(), text, f)
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]any{"hits": hits, "hasMore": more})
	return nil
}

// react answers POST /api/items/{id}/reactions {emoji} (adds the user's
// reaction) and DELETE /api/items/{id}/reactions?emoji= (removes it).
func (s *Server) react(w http.ResponseWriter, r *http.Request) error {
	emoji := r.URL.Query().Get("emoji")
	if r.Method == http.MethodPost || r.ContentLength > 0 {
		var in struct {
			Emoji string `json:"emoji"`
		}
		if err := decode(r, &in); err != nil {
			return err
		}
		if in.Emoji != "" {
			emoji = in.Emoji
		}
	}
	it, err := s.Engine.Writer.React(r.Context(), r.PathValue("id"), domain.Author{Type: domain.AuthorUser}, emoji,
		r.Method == http.MethodPost, false)
	if err != nil {
		if err == store.ErrNotFound {
			return notFoundErr("message")
		}
		return err
	}
	writeJSON(w, 200, it)
	return nil
}
