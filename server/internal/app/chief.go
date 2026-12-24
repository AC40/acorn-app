package app

import "net/http"

// pokesChief lets the chief of staff look again after a change: with a new
// mail account or calendar there is more to watch.
func (a *App) pokesChief(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r)
		if r.Method != http.MethodGet {
			a.Chief.Poke()
		}
	})
}
