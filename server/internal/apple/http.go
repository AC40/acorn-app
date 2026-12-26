package apple

import (
	"errors"
	"net/http"
	"slices"
	"strings"

	"acorn/internal/httpx"
	"acorn/internal/store"
)

// Handler serves /api/apple for paired apps:
//
//	GET /api/apple                 Overview
//	PUT /api/apple/bots/{botId}    {kinds: [...]} → Overview
func (s *Service) Handler() http.Handler {
	mux := http.NewServeMux()
	reply := func(w http.ResponseWriter, r *http.Request) error {
		ov, err := s.Overview(r.Context())
		if err != nil {
			return err
		}
		httpx.Write(w, 200, ov)
		return nil
	}
	mux.Handle("GET /api/apple", httpx.HandlerFunc(reply))
	mux.Handle("PUT /api/apple/bots/{botId}", httpx.HandlerFunc(func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			Kinds []string `json:"kinds"`
		}
		if err := httpx.Decode(r, &in); err != nil {
			return err
		}
		if in.Kinds == nil {
			return httpx.Invalid("The request is not valid.", "Send {\"kinds\": [...]}.")
		}
		for _, k := range in.Kinds {
			if !slices.ContainsFunc(kinds, func(i kindInfo) bool { return i.id == k }) {
				return httpx.Invalid("Unknown kind of data: "+k+".", "Use: "+strings.ToLower(names(every))+".")
			}
		}
		b, err := s.Store.Bot(r.Context(), r.PathValue("botId"))
		if errors.Is(err, store.ErrNotFound) {
			return httpx.Err(404, "not_found", "This bot does not exist.", "It may have been deleted.")
		}
		if err != nil {
			return err
		}
		if err := s.SetGrants(r.Context(), b.ID, in.Kinds); err != nil {
			return err
		}
		return reply(w, r)
	}))
	return mux
}
