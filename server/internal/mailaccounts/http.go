package mailaccounts

import (
	"context"
	"errors"
	"net/http"
	"time"

	"acorn/internal/httpx"
	"acorn/internal/store"
)

// inWords puts an error into words for the user.
func inWords(err error) error {
	var ue *UserError
	switch {
	case errors.As(err, &ue) && ue.Code == CodeInvalid:
		return httpx.Invalid(ue.Msg, ue.Hint)
	case errors.As(err, &ue):
		return httpx.Err(422, string(ue.Code), ue.Msg, ue.Hint)
	case errors.Is(err, store.ErrNotFound):
		return httpx.Err(404, "not_found", "This mail account does not exist.", "It may have been removed.")
	case errors.Is(err, context.DeadlineExceeded):
		return httpx.Err(504, "servers", "The mail server does not answer.", "Try again in a moment.")
	}
	return err
}

// Handler serves /api/mail for the apps. The caller checks the device token.
func (s *Service) Handler() http.Handler {
	mux := http.NewServeMux()
	// handle limits the time and writes the answer. A nil answer means the
	// overview.
	handle := func(pattern string, f func(ctx context.Context, r *http.Request) (int, any, error)) {
		mux.Handle(pattern, httpx.HandlerFunc(func(w http.ResponseWriter, r *http.Request) error {
			ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
			defer cancel()
			status, out, err := f(ctx, r)
			if err == nil && out == nil {
				out, err = s.Overview(ctx)
			}
			if err != nil {
				return inWords(err)
			}
			httpx.Write(w, status, out)
			return nil
		}))
	}
	account := func(ctx context.Context, status int, id string) (int, any, error) {
		v, err := s.View(ctx, id)
		return status, v, err
	}

	handle("GET /api/mail", func(context.Context, *http.Request) (int, any, error) { return 200, nil, nil })
	handle("POST /api/mail/lookup", func(ctx context.Context, r *http.Request) (int, any, error) {
		var in struct {
			Address string `json:"address"`
		}
		if err := httpx.Decode(r, &in); err != nil {
			return 0, nil, err
		}
		l, err := s.Lookup(ctx, in.Address)
		return 200, l, err
	})
	handle("POST /api/mail/accounts", func(ctx context.Context, r *http.Request) (int, any, error) {
		var in Input
		if err := httpx.Decode(r, &in); err != nil {
			return 0, nil, err
		}
		a, err := s.Add(ctx, in)
		if err != nil {
			return 0, nil, err
		}
		return account(ctx, 201, a.ID)
	})
	handle("PATCH /api/mail/accounts/{id}", func(ctx context.Context, r *http.Request) (int, any, error) {
		var in Input
		if err := httpx.Decode(r, &in); err != nil {
			return 0, nil, err
		}
		a, err := s.Update(ctx, r.PathValue("id"), in)
		if err != nil {
			return 0, nil, err
		}
		return account(ctx, 200, a.ID)
	})
	handle("DELETE /api/mail/accounts/{id}", func(ctx context.Context, r *http.Request) (int, any, error) {
		return 200, nil, s.Delete(context.WithoutCancel(ctx), r.PathValue("id"))
	})
	handle("POST /api/mail/accounts/{id}/check", func(ctx context.Context, r *http.Request) (int, any, error) {
		if _, err := s.Check(ctx, r.PathValue("id")); err != nil {
			return 0, nil, err
		}
		return account(ctx, 200, r.PathValue("id"))
	})
	handle("PATCH /api/mail/settings", func(ctx context.Context, r *http.Request) (int, any, error) {
		var in struct {
			KeepDays          *int    `json:"keepDays"`
			MicrosoftClientID *string `json:"microsoftClientId"`
			MicrosoftTenant   *string `json:"microsoftTenant"`
		}
		if err := httpx.Decode(r, &in); err != nil {
			return 0, nil, err
		}
		if in.KeepDays != nil {
			if err := s.SetKeepDays(ctx, *in.KeepDays); err != nil {
				return 0, nil, err
			}
		}
		if in.MicrosoftClientID != nil || in.MicrosoftTenant != nil {
			if err := s.SetMicrosoft(ctx, in.MicrosoftClientID, in.MicrosoftTenant); err != nil {
				return 0, nil, err
			}
		}
		return 200, nil, nil
	})
	handle("POST /api/mail/microsoft/start", func(ctx context.Context, r *http.Request) (int, any, error) {
		var in struct {
			Input
			Redirect string `json:"redirectUri"`
		}
		if err := httpx.Decode(r, &in); err != nil {
			return 0, nil, err
		}
		v, err := s.StartMicrosoft(ctx, in.Input, in.Redirect)
		return 200, v, err
	})
	handle("POST /api/mail/microsoft/finish", func(ctx context.Context, r *http.Request) (int, any, error) {
		var in Answer
		if err := httpx.Decode(r, &in); err != nil {
			return 0, nil, err
		}
		a, notice, err := s.FinishMicrosoft(ctx, in)
		if err != nil {
			return 0, nil, err
		}
		v, err := s.View(ctx, a.ID)
		return 200, map[string]any{"account": v, "notice": notice}, err
	})
	return mux
}
