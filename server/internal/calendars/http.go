package calendars

import (
	"context"
	"errors"
	"net/http"

	"acorn/internal/httpx"
	"acorn/internal/store"
)

// Handler serves /api/calendars for paired apps:
//
//	GET    /api/calendars                       Overview
//	POST   /api/calendars/accounts              Input → 201 Account
//	PATCH  /api/calendars/accounts/{id}         Input → Account
//	DELETE /api/calendars/accounts/{id}         → Overview
//	POST   /api/calendars/accounts/{id}/check   → Account
func (s *Service) Handler() http.Handler {
	mux := http.NewServeMux()
	handle := func(pattern string, status int, f func(r *http.Request) (any, error)) {
		mux.Handle(pattern, httpx.HandlerFunc(func(w http.ResponseWriter, r *http.Request) error {
			v, err := f(r)
			if errors.Is(err, store.ErrNotFound) {
				return httpx.Err(404, "not_found", "This account is not there any more.", "")
			}
			if err != nil {
				return err
			}
			httpx.Write(w, status, v)
			return nil
		}))
	}
	set := func(r *http.Request) (any, error) {
		var in Input
		if err := httpx.Decode(r, &in); err != nil {
			return nil, err
		}
		return s.Set(r.Context(), r.PathValue("id"), in) // no id: a new account
	}
	handle("GET /api/calendars", 200, func(r *http.Request) (any, error) { return s.Overview(r.Context()) })
	handle("POST /api/calendars/accounts", 201, set)
	handle("PATCH /api/calendars/accounts/{id}", 200, set)
	handle("DELETE /api/calendars/accounts/{id}", 200, func(r *http.Request) (any, error) {
		ctx := context.WithoutCancel(r.Context())
		if err := s.Delete(ctx, r.PathValue("id")); err != nil {
			return nil, err
		}
		return s.Overview(ctx)
	})
	handle("POST /api/calendars/accounts/{id}/check", 200, func(r *http.Request) (any, error) { return s.Check(r.Context(), r.PathValue("id")) })
	return mux
}
