package chief

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"time"

	"acorn/internal/domain"
	"acorn/internal/store"
)

// view is what the app shows for one bot.
type view struct {
	domain.ChiefSettings
	// Mail and Calendar: what it can watch. Without mail there is little for
	// a chief of staff to do, and the app says so.
	Mail     int             `json:"mail"`
	Calendar bool            `json:"calendar"`
	Open     int             `json:"open"`
	Lessons  []domain.Lesson `json:"lessons"`
}

func (s *Service) view(ctx context.Context, botID string) (view, error) {
	c, err := s.Settings(ctx, botID)
	if err != nil {
		return view{}, err
	}
	v := view{ChiefSettings: c, Calendar: s.Calendar != nil && s.Calendar(ctx, botID)}
	accounts, err := s.Mail.ForBot(ctx, botID)
	if err != nil {
		return v, err
	}
	open, err := s.Store.OpenWork(ctx, botID)
	if err != nil {
		return v, err
	}
	v.Mail, v.Open = len(accounts), len(open)
	v.Lessons, err = s.Store.Lessons(ctx, botID, 200)
	return v, err
}

// workInput is work as the user types it. A field that is not there stays.
type workInput struct {
	What    *string `json:"what"`
	Who     *string `json:"who"`
	Owner   *string `json:"owner"`
	Note    *string `json:"note"`
	Due     *string `json:"due"` // RFC 3339, "2026-03-14", or "" for none
	DayOnly *bool   `json:"dayOnly"`
	State   *string `json:"state"`
}

func (s *Service) apply(ctx context.Context, w *domain.WorkItem, in workInput) error {
	if in.Due != nil {
		if t, err := time.Parse(time.RFC3339, *in.Due); err == nil {
			w.Due, w.DayOnly = &t, false
			in.Due = nil
		}
	}
	if err := s.fill(ctx, w, workArgs{What: in.What, Who: in.Who, Owner: in.Owner, Note: in.Note, Due: in.Due}); err != nil {
		return errors.Join(ErrInvalid, err)
	}
	if in.DayOnly != nil {
		w.DayOnly = *in.DayOnly && w.Due != nil
	}
	if in.State != nil && *in.State != w.State {
		if !slices.Contains([]string{domain.WorkOpen, domain.WorkDone, domain.WorkDropped}, *in.State) {
			return errors.Join(ErrInvalid, errors.New("state is open, done or dropped"))
		}
		w.State, w.Closed, w.ClosedAt = *in.State, "", nil
		if w.State != domain.WorkOpen {
			now := s.Now()
			w.Closed, w.ClosedAt = "closed by the user", &now
		}
	}
	return nil
}

// Handler serves /api/chief for the user's devices.
func (s *Service) Handler() http.Handler {
	mux := http.NewServeMux()
	// handle checks the bot in the path, decodes the body and answers.
	handle := func(pattern string, f func(r *http.Request, botID string, body *json.Decoder) (any, error)) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			id := r.PathValue("botId")
			if id != "" {
				if _, err := s.Store.Bot(r.Context(), id); err != nil {
					s.fail(w, err)
					return
				}
			}
			out, err := f(r, id, json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)))
			if err != nil {
				s.fail(w, err)
				return
			}
			answer(w, 200, out)
		})
	}
	decode := func(d *json.Decoder, v any) error {
		if err := d.Decode(v); err != nil {
			return errors.Join(ErrInvalid, err)
		}
		return nil
	}
	handle("GET /api/chief/{botId}", func(r *http.Request, bot string, _ *json.Decoder) (any, error) { return s.view(r.Context(), bot) })
	handle("PUT /api/chief/{botId}", func(r *http.Request, bot string, b *json.Decoder) (any, error) {
		var p Patch
		if err := decode(b, &p); err != nil {
			return nil, err
		}
		if _, err := s.Set(r.Context(), bot, p); err != nil {
			return nil, err
		}
		return s.view(r.Context(), bot)
	})
	handle("GET /api/chief/{botId}/work", func(r *http.Request, bot string, _ *json.Decoder) (any, error) {
		open, err := s.Store.OpenWork(r.Context(), bot)
		if err != nil {
			return nil, err
		}
		closed, err := s.Store.ClosedWork(r.Context(), bot, s.Now().AddDate(0, 0, -30))
		return map[string]any{"open": open, "closed": closed}, err
	})
	handle("POST /api/chief/{botId}/work", func(r *http.Request, bot string, b *json.Decoder) (any, error) {
		var in workInput
		if err := decode(b, &in); err != nil {
			return nil, err
		}
		w := domain.WorkItem{ID: domain.NewID(), BotID: bot, Owner: domain.WorkOfUser, Source: "user", State: domain.WorkOpen}
		if err := s.apply(r.Context(), &w, in); err != nil {
			return nil, err
		}
		if err := s.Save(r.Context(), w); err != nil {
			return nil, err
		}
		return s.Store.Work(r.Context(), w.ID)
	})
	handle("PATCH /api/chief/{botId}/work/{id}", func(r *http.Request, bot string, b *json.Decoder) (any, error) {
		w, err := s.own(r.Context(), bot, r.PathValue("id"))
		if err != nil {
			return nil, err
		}
		var in workInput
		if err := decode(b, &in); err != nil {
			return nil, err
		}
		if err := s.apply(r.Context(), &w, in); err != nil {
			return nil, err
		}
		if err := s.Save(r.Context(), w); err != nil {
			return nil, err
		}
		return s.Store.Work(r.Context(), w.ID)
	})
	handle("DELETE /api/chief/{botId}/work/{id}", func(r *http.Request, bot string, _ *json.Decoder) (any, error) {
		w, err := s.own(r.Context(), bot, r.PathValue("id"))
		if err != nil {
			return nil, err
		}
		if err := s.Store.DeleteWork(r.Context(), w.ID); err != nil {
			return nil, err
		}
		s.changed(bot)
		s.syncDue(r.Context(), bot)
		return map[string]bool{"ok": true}, nil
	})
	handle("GET /api/chief/{botId}/told", func(r *http.Request, bot string, _ *json.Decoder) (any, error) {
		l, err := s.Store.ToldSince(r.Context(), bot, s.Now().AddDate(0, 0, -30))
		slices.Reverse(l)
		return map[string]any{"told": l}, err
	})
	handle("POST /api/chief/told/{id}/feedback", func(r *http.Request, _ string, b *json.Decoder) (any, error) {
		var in struct{ Kind, Note string }
		if err := decode(b, &in); err != nil {
			return nil, err
		}
		return s.Judge(r.Context(), r.PathValue("id"), in.Kind, in.Note)
	})
	handle("DELETE /api/chief/{botId}/lessons/{id}", func(r *http.Request, bot string, _ *json.Decoder) (any, error) {
		if err := s.Store.DeleteLesson(r.Context(), bot, r.PathValue("id")); err != nil {
			return nil, err
		}
		s.changed(bot)
		return s.view(r.Context(), bot)
	})
	return mux
}

func answer(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Service) fail(w http.ResponseWriter, err error) {
	status, code, msg := 500, "internal", "Something went wrong on the server."
	switch {
	case errors.Is(err, store.ErrNotFound):
		status, code, msg = 404, "not_found", "This is not there any more."
	case errors.Is(err, ErrInvalid):
		status, code, msg = 400, "invalid", "The request is not valid: "+err.Error()
	default:
		s.Log.Error("chief: request failed", "err", err)
	}
	answer(w, status, map[string]any{"error": map[string]string{"code": code, "message": msg}})
}
