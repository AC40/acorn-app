package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	"acorn/internal/domain"
)

// routineReports lists what a routine told the user, newest first.
func (s *Server) routineReports(w http.ResponseWriter, r *http.Request) error {
	list, err := s.Routines.Reports(r.Context(), r.PathValue("id"))
	if err != nil {
		return toNotFound(err, "routine")
	}
	writeJSON(w, 200, list)
	return nil
}

// forgetReports clears what a routine remembers.
func (s *Server) forgetReports(w http.ResponseWriter, r *http.Request) error {
	if err := s.Routines.ForgetReports(r.Context(), r.PathValue("id")); err != nil {
		return toNotFound(err, "routine")
	}
	w.WriteHeader(204)
	return nil
}

// answerSuggestion adds or declines a routine a bot suggested. With
// "routine" the user changed it before adding it.
func (s *Server) answerSuggestion(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Action  string               `json:"action"` // add | dismiss
		Routine *domain.RoutineInput `json:"routine"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if in.Action != "add" && in.Action != "dismiss" {
		return invalidErr("action must be add or dismiss")
	}
	ctx := r.Context()
	s.cardMu.Lock() // two devices may answer at the same time
	defer s.cardMu.Unlock()
	it, err := s.Store.Item(ctx, r.PathValue("id"))
	if err != nil || it.Kind != domain.KindRoutineSuggestion {
		return notFoundErr("suggestion")
	}
	var d domain.RoutineSuggestionData
	if err := json.Unmarshal(it.Data, &d); err != nil {
		return err
	}
	if d.State == domain.SuggestionAdded {
		return errf(409, "already_added", "This routine was already added.", "You find it under Routines.")
	}
	var made *domain.Routine
	if in.Action == "add" {
		want := d.Routine
		if in.Routine != nil {
			want = *in.Routine
			if want.BotID == "" {
				want.BotID = d.Routine.BotID
			}
		}
		rt, err := s.Routines.Create(ctx, want, "bot")
		if err != nil {
			return err
		}
		made = &rt
		d.State, d.RoutineID, d.Routine.Name, d.WhenText = domain.SuggestionAdded, rt.ID, rt.Name, rt.HumanSchedule
	} else {
		d.State = domain.SuggestionDismissed
	}
	it.Data = domain.MustJSON(d)
	if err := s.Engine.Writer.Update(ctx, &it); err != nil {
		return err
	}
	s.tellSuggester(ctx, it, d)
	writeJSON(w, 200, map[string]any{"item": it, "routine": made})
	return nil
}

// tellSuggester lets the bot know the answer with the user's next message.
func (s *Server) tellSuggester(ctx context.Context, it domain.Item, d domain.RoutineSuggestionData) {
	if it.Author.ID == nil {
		return
	}
	text := fmt.Sprintf("The user added the routine %q you suggested (id %s, %s).", d.Routine.Name, d.RoutineID, d.WhenText)
	if d.State == domain.SuggestionDismissed {
		text = fmt.Sprintf("The user said no to the routine %q you suggested. Do not suggest it again.", d.Routine.Name)
	}
	s.Engine.TellLater(ctx, *it.Author.ID, text)
}

// signInCards is what a connection service offers for the cards that ask
// the user to sign in again.
type signInCards interface {
	DismissSignIn(ctx context.Context, itemID string) (domain.Item, error)
}

// dismissSignIn answers "Not now" on a sign-in card.
func (s *Server) dismissSignIn(w http.ResponseWriter, r *http.Request) error {
	c, ok := s.Connections.(signInCards)
	if !ok {
		return notFoundErr("sign-in card")
	}
	it, err := c.DismissSignIn(r.Context(), r.PathValue("id"))
	if err != nil {
		return toNotFound(err, "sign-in card")
	}
	writeJSON(w, 200, it)
	return nil
}
