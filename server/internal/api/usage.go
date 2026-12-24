package api

import (
	"errors"
	"net/http"
	"strings"

	"acorn/internal/usage"
)

var usageGroups = map[string]bool{"bot": true, "model": true, "provider": true, "routine": true, "day": true}

// getUsage: GET /api/usage?range=today|7d|30d|month&botId=&groupBy=bot,model
func (s *Server) getUsage(w http.ResponseWriter, r *http.Request) error {
	if s.Usage == nil {
		return errf(503, "not_configured", "Usage is not recorded on this server.", "Update the server.")
	}
	q := usage.Query{Range: r.URL.Query().Get("range"), BotID: r.URL.Query().Get("botId")}
	if g := strings.TrimSpace(r.URL.Query().Get("groupBy")); g != "" {
		for _, x := range strings.Split(g, ",") {
			x = strings.TrimSpace(x)
			if !usageGroups[x] {
				return invalidErr("groupBy takes bot, model, provider, routine and day")
			}
			q.GroupBy = append(q.GroupBy, x)
		}
	}
	if q.BotID != "" {
		b, err := s.Store.Bot(r.Context(), q.BotID)
		if err != nil {
			return notFoundErr("bot")
		}
		q.BotID = b.ID
	}
	rep, err := s.Usage.Report(r.Context(), q)
	if errors.Is(err, usage.ErrBadRange) {
		return invalidErr("range is today, 7d, 30d or month")
	}
	if err != nil {
		return err
	}
	writeJSON(w, 200, rep)
	return nil
}

// getLimits: GET /api/usage/limits?refresh=1
func (s *Server) getLimits(w http.ResponseWriter, r *http.Request) error {
	out := []usage.Limits{}
	if s.Limits != nil {
		out = s.Limits.All(r.Context(), r.URL.Query().Get("refresh") == "1")
	}
	writeJSON(w, 200, map[string]any{"providers": out})
	return nil
}
