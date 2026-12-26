package api

import (
	"net/http"

	"acorn/internal/domain"
	"acorn/internal/httpx"
)

// What the programs of the bots may take (docs/PROTOCOL.md, "Limits of
// bots"). The own limits of a bot are changed with PATCH /api/bots/{id}.
func (s *Server) botLimitRoutes() {
	s.device("GET /api/bot-limits", func(w http.ResponseWriter, r *http.Request) error {
		return s.writeBotLimits(w, r)
	})
	s.device("PUT /api/bot-limits", func(w http.ResponseWriter, r *http.Request) error {
		var in domain.BotLimits
		if err := decode(r, &in); err != nil {
			return err
		}
		if p := in.Problem(); p != "" {
			return invalidErr(p)
		}
		if err := s.BotLimits.SetAll(r.Context(), in); err != nil {
			return err
		}
		return s.writeBotLimits(w, r)
	})
}

func (s *Server) writeBotLimits(w http.ResponseWriter, r *http.Request) error {
	st, err := s.BotLimits.State(r.Context())
	if err != nil {
		return err
	}
	httpx.Write(w, 200, st)
	return nil
}
