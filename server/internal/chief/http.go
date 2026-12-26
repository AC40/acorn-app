package chief

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"time"

	"acorn/internal/domain"
	"acorn/internal/httpx"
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
	v := view{ChiefSettings: c, Calendar: s.Calendar(ctx, botID)}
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
	What  *string `json:"what"`
	Who   *string `json:"who"`
	Owner *string `json:"owner"`
	Note  *string `json:"note"`
	Due   *string `json:"due"` // RFC 3339, "2026-03-14", or "" for none
	State *string `json:"state"`
}

// apply makes a change of the user.
func (s *Service) apply(ctx context.Context, w *domain.WorkItem, in workInput) error {
	if in.Due != nil {
		if t, err := time.Parse(time.RFC3339, *in.Due); err == nil {
			w.Due, w.DayOnly = &t, false
			in.Due = nil
		}
	}
	if err := s.fill(ctx, w, workArgs{What: in.What, Who: in.Who, Owner: in.Owner, Note: in.Note, Due: in.Due}); err != nil {
		return err
	}
	if in.State != nil && *in.State != w.State {
		if !slices.Contains([]string{domain.WorkOpen, domain.WorkDone, domain.WorkDropped}, *in.State) {
			return invalid("state is open, done or dropped")
		}
		w.State, w.Closed, w.ClosedAt = *in.State, "", nil
		if w.State != domain.WorkOpen {
			now := s.Now()
			w.Closed, w.ClosedAt = "closed by the user", &now
		}
	}
	userDealtWith(w)
	return nil
}

// Handler serves /api/chief for the user's devices.
func (s *Service) Handler() http.Handler {
	mux := http.NewServeMux()
	// handle checks the bot in the path and answers.
	handle := func(pattern string, f func(r *http.Request, botID string) (any, error)) {
		mux.Handle(pattern, httpx.HandlerFunc(func(w http.ResponseWriter, r *http.Request) error {
			id := r.PathValue("botId")
			if id != "" {
				if _, err := s.Store.Bot(r.Context(), id); err != nil {
					return inWords(err)
				}
			}
			out, err := f(r, id)
			if err != nil {
				return inWords(err)
			}
			httpx.Write(w, 200, out)
			return nil
		}))
	}
	handle("GET /api/chief/{botId}", func(r *http.Request, bot string) (any, error) { return s.view(r.Context(), bot) })
	handle("PUT /api/chief/{botId}", func(r *http.Request, bot string) (any, error) {
		var p Patch
		if err := httpx.Decode(r, &p); err != nil {
			return nil, err
		}
		if _, err := s.Set(r.Context(), bot, p); err != nil {
			return nil, err
		}
		return s.view(r.Context(), bot)
	})
	handle("GET /api/chief/{botId}/work", func(r *http.Request, bot string) (any, error) {
		open, err := s.Store.OpenWork(r.Context(), bot)
		if err != nil {
			return nil, err
		}
		closed, err := s.Store.ClosedWork(r.Context(), bot, s.Now().AddDate(0, 0, -30))
		return map[string]any{"open": open, "closed": closed}, err
	})
	handle("POST /api/chief/{botId}/work", func(r *http.Request, bot string) (any, error) {
		var in workInput
		if err := httpx.Decode(r, &in); err != nil {
			return nil, err
		}
		w := domain.WorkItem{ID: domain.NewID(), BotID: bot, Owner: domain.WorkOfUser, Source: domain.WorkSource{By: domain.WorkByUser}, State: domain.WorkOpen}
		if err := s.apply(r.Context(), &w, in); err != nil {
			return nil, err
		}
		if err := s.save(r.Context(), w, domain.ChangedByUser); err != nil {
			return nil, err
		}
		return s.Store.Work(r.Context(), w.ID)
	})
	handle("PATCH /api/chief/{botId}/work/{id}", func(r *http.Request, bot string) (any, error) {
		var in workInput
		if err := httpx.Decode(r, &in); err != nil {
			return nil, err
		}
		for {
			w, err := s.own(r.Context(), bot, r.PathValue("id"))
			if err != nil {
				return nil, err
			}
			if err := s.apply(r.Context(), &w, in); err != nil {
				return nil, err
			}
			err = s.save(r.Context(), w, domain.ChangedByUser)
			if errors.Is(err, store.ErrConflict) {
				continue // a run was faster: the user's change goes on top of its
			}
			if err != nil {
				return nil, err
			}
			return s.Store.Work(r.Context(), w.ID)
		}
	})
	handle("DELETE /api/chief/{botId}/work/{id}", func(r *http.Request, bot string) (any, error) {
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
	handle("GET /api/chief/{botId}/told", func(r *http.Request, bot string) (any, error) {
		l, err := s.Store.ToldSince(r.Context(), bot, s.Now().AddDate(0, 0, -30))
		slices.Reverse(l)
		return map[string]any{"told": l}, err
	})
	handle("POST /api/chief/told/{id}/feedback", func(r *http.Request, _ string) (any, error) {
		var in struct{ Kind, Note string }
		if err := httpx.Decode(r, &in); err != nil {
			return nil, err
		}
		return s.Judge(r.Context(), r.PathValue("id"), in.Kind, in.Note)
	})
	handle("DELETE /api/chief/{botId}/lessons/{id}", func(r *http.Request, bot string) (any, error) {
		if err := s.Store.DeleteLesson(r.Context(), bot, r.PathValue("id")); err != nil {
			return nil, err
		}
		s.changed(bot)
		return s.view(r.Context(), bot)
	})
	return mux
}

// inWords puts an error into words for the user.
func inWords(err error) error {
	var bad invalid
	switch {
	case errors.Is(err, store.ErrNotFound):
		return httpx.Err(404, "not_found", "This is not there any more.", "")
	case errors.As(err, &bad):
		return httpx.Invalid("The request is not valid: "+string(bad), "")
	}
	return err
}
