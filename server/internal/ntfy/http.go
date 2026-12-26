package ntfy

import (
	"net/http"

	"acorn/internal/httpx"
)

// Handler serves /api/ntfy (mount it with device auth).
func (s *Service) Handler() http.Handler {
	mux := http.NewServeMux()
	handle := func(pattern string, f func(r *http.Request) (View, error)) {
		mux.Handle(pattern, httpx.HandlerFunc(func(w http.ResponseWriter, r *http.Request) error {
			v, err := f(r)
			if err != nil {
				return err
			}
			httpx.Write(w, 200, v)
			return nil
		}))
	}
	handle("GET /api/ntfy", func(r *http.Request) (View, error) { return s.Get(r.Context()) })
	handle("PATCH /api/ntfy", func(r *http.Request) (View, error) {
		var in Input
		if err := httpx.Decode(r, &in); err != nil {
			return View{}, err
		}
		return s.Set(r.Context(), in)
	})
	handle("POST /api/ntfy/test", func(r *http.Request) (View, error) { return s.Test(r.Context()) })
	return mux
}
