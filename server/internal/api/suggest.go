package api

import (
	"net/http"

	"acorn/internal/engine"
)

// suggestNext answers with a suggested next message of the user. It is a
// nicety: when the brain cannot give one, the text is empty and the reason
// is in the server's log.
func (s *Server) suggestNext(w http.ResponseWriter, r *http.Request) error {
	o, err := s.threadOwner(r)
	if err != nil {
		return err
	}
	bot, threadID := o.bot, ""
	if o.group != nil {
		threadID = o.group.ThreadID
		if len(o.group.MemberIDs) == 0 {
			writeJSON(w, 200, engine.Suggestion{})
			return nil
		}
		lead, err := s.Store.Bot(r.Context(), o.group.MemberIDs[0])
		if err != nil {
			return err
		}
		bot = &lead
	} else {
		threadID = bot.ThreadID
	}
	out, err := s.Engine.SuggestNext(r.Context(), *bot, threadID)
	if err != nil && r.Context().Err() == nil {
		s.Log.Info("api: no suggested message", "bot", bot.ID, "err", err)
	}
	writeJSON(w, 200, out)
	return nil
}
