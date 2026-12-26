package api

import (
	"net/http"

	"acorn/internal/httpx"
)

// botInternet says what the choice under "Use the internet" does for a bot on
// this server (docs/PROTOCOL.md, "Websites of a bot"). The choice itself is a
// part of the permissions of the bot.
func (s *Server) botInternet(w http.ResponseWriter, r *http.Request) error {
	bot, err := s.Bots.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		return err
	}
	httpx.Write(w, 200, s.Sites.State(r.Context(), bot))
	return nil
}
