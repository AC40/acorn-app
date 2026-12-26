package api

import (
	"net/http"
	"time"

	"acorn/internal/httpx"
)

// routineWeek answers when routines ran and will run in seven days. start is
// a day of the user ("2026-12-24"); left out, it is today.
func (s *Server) routineWeek(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	botID, err := s.botID(r.Context(), q.Get("botId"))
	if err != nil {
		return err
	}
	var start time.Time
	if v := q.Get("start"); v != "" {
		if start, err = time.Parse(time.DateOnly, v); err != nil {
			return invalidErr("start must be a day such as 2026-12-24")
		}
		if d := time.Until(start).Abs(); d > 366*24*time.Hour {
			return invalidErr("start must be within a year from now")
		}
	}
	week, err := s.Routines.Week(r.Context(), botID, start)
	if err != nil {
		return err
	}
	httpx.Write(w, 200, week)
	return nil
}
