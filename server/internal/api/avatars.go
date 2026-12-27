package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"acorn/internal/domain"
	"acorn/internal/figures"
	"acorn/internal/httpx"
	"acorn/internal/runtime"
)

// drawShapes lets a brain draw shapes for an avatar. Nothing is saved: the
// user picks one, and the app saves it with the bot.
func (s *Server) drawShapes(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Idea string `json:"idea"`
		// BotID is the bot whose brain draws; without it Brain does, for a
		// bot that is only being made.
		BotID string        `json:"botId"`
		Brain *domain.Brain `json:"brain"`
		// From is a shape to change, and Change what shall be different.
		From   *domain.AvatarFigure `json:"from"`
		Change string               `json:"change"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	in.Idea, in.Change = strings.TrimSpace(in.Idea), strings.TrimSpace(in.Change)
	switch {
	case in.Idea == "":
		return invalidErr("say what the shape should be")
	case utf8.RuneCountInString(in.Idea) > figures.MaxIdea || utf8.RuneCountInString(in.Change) > figures.MaxIdea:
		return invalidErr("that is too long for a shape")
	case in.From != nil && in.Change == "":
		return invalidErr("say what should be different")
	case in.BotID == "" && in.Brain == nil:
		return invalidErr("choose a brain first")
	}
	if in.From != nil {
		if err := in.From.Check(); err != nil {
			return invalidErr("the shape is not valid: " + err.Error())
		}
	}
	bot, err := s.botID(r.Context(), in.BotID)
	if err != nil {
		return err
	}
	var brain domain.Brain
	if bot == "" {
		if err := in.Brain.Check(); err != nil {
			return invalidErr(err.Error())
		}
		brain = *in.Brain
	}
	// The app waits a little longer than this.
	ctx, cancel := context.WithTimeout(r.Context(), 4*time.Minute)
	defer cancel()
	// Low effort: tried on 2026-12-26, the shapes are as good as with more, in
	// 25 seconds and not in 100.
	shapes, err := figures.Draw(ctx, func(ctx context.Context, system, prompt string) (string, error) {
		return s.Engine.AskPlain(ctx, bot, brain, "low", system, prompt, runtime.UseAvatar)
	}, figures.Wish{Idea: in.Idea, From: in.From, Change: in.Change})
	if errors.Is(err, figures.ErrNone) {
		return httpx.Err(502, "no_shape", "The brain drew nothing that looks right.", "Try again, or say it in another way. Things with a clear outline work best.")
	}
	if err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return httpx.Err(504, "too_slow", "The brain took too long to draw.", "Try again, or choose a faster model for the bot.")
	}
	if err != nil {
		return err
	}
	httpx.Write(w, 200, map[string]any{"shapes": shapes})
	return nil
}
