package api

import (
	"net/http"

	"acorn/internal/engine"
	"acorn/internal/httpx"
)

// suggestNext answers with a suggested next message of the user. It is a
// nicety: when the brain cannot give one, the text is empty and the reason
// is in the server's log.
func (s *Server) suggestNext(w http.ResponseWriter, r *http.Request) error {
	th, err := s.thread(r)
	if err != nil {
		return err
	}
	bot, err := th.answerer(r.Context())
	if err != nil {
		return err
	}
	if bot == nil {
		httpx.Write(w, 200, engine.Suggestion{})
		return nil
	}
	out, err := s.Engine.SuggestNext(r.Context(), *bot, th.id())
	if err != nil && r.Context().Err() == nil {
		s.Log.Info("api: no suggested message", "bot", bot.ID, "err", err)
	}
	httpx.Write(w, 200, out)
	return nil
}
