package apple

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
)

// Handler serves /api/apple for paired apps:
//
//	GET /api/apple                 Overview
//	PUT /api/apple/bots/{botId}    {kinds: [...]} → Overview
func (s *Service) Handler() http.Handler {
	mux := http.NewServeMux()
	reply := func(w http.ResponseWriter, r *http.Request) {
		ov, err := s.Overview(r.Context())
		if err != nil {
			fail(w, 500, "internal", "Something went wrong on the server.", "Try again.")
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(ov)
	}
	mux.HandleFunc("GET /api/apple", reply)
	mux.HandleFunc("PUT /api/apple/bots/{botId}", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Kinds []string `json:"kinds"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&in); err != nil || in.Kinds == nil {
			fail(w, 400, "invalid", "The request is not valid.", "Send {\"kinds\": [...]}.")
			return
		}
		for _, k := range in.Kinds {
			if !slices.Contains(Kinds, k) {
				fail(w, 400, "invalid", "Unknown kind of data: "+k+".", "Use: "+strings.Join(Kinds, ", ")+".")
				return
			}
		}
		b, err := s.Store.Bot(r.Context(), r.PathValue("botId"))
		if err != nil {
			fail(w, 404, "not_found", "This bot does not exist.", "It may have been deleted.")
			return
		}
		if err := s.SetGrants(r.Context(), b.ID, in.Kinds); err != nil {
			fail(w, 500, "internal", "The change was not saved.", "Try again.")
			return
		}
		reply(w, r)
	})
	return mux
}

func fail(w http.ResponseWriter, status int, code, msg, hint string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": code, "message": msg, "hint": hint}})
}
