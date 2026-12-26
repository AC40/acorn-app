package routines

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"acorn/internal/domain"
	"acorn/internal/store"
	"acorn/internal/threads"
)

// ErrAdded is returned for a suggestion whose routine is there already.
var ErrAdded = errors.New("this routine was already added")

// AnswerSuggestion adds or declines the routine a bot suggested on the card
// itemID. changed is the routine as the user edited it (nil: as suggested).
// tell gives the bot the answer.
func (s *Service) AnswerSuggestion(ctx context.Context, itemID string, add bool, changed *domain.RoutineInput, tell func(ctx context.Context, botID, text string)) (domain.Item, *domain.Routine, error) {
	s.cardMu.Lock() // two devices may answer at the same time
	defer s.cardMu.Unlock()
	it, err := s.store.Item(ctx, itemID)
	if err != nil {
		return it, nil, err
	}
	if it.Kind != domain.KindRoutineSuggestion {
		return it, nil, store.ErrNotFound
	}
	var d domain.RoutineSuggestionData
	if err := json.Unmarshal(it.Data, &d); err != nil {
		return it, nil, err
	}
	if d.State == domain.SuggestionAdded {
		return it, nil, ErrAdded
	}
	var made *domain.Routine
	d.State = domain.SuggestionDismissed
	text := fmt.Sprintf("The user said no to the routine %q you suggested. Do not suggest it again.", d.Routine.Name)
	if add {
		want := d.Routine
		if changed != nil {
			want = *changed
			if want.BotID == "" {
				want.BotID = d.Routine.BotID
			}
		}
		r, err := s.Create(ctx, want, "bot")
		if err != nil {
			return it, nil, err
		}
		made = &r
		d.State, d.RoutineID, d.Routine.Name, d.WhenText = domain.SuggestionAdded, r.ID, r.Name, r.HumanSchedule
		text = fmt.Sprintf("The user added the routine %q you suggested (id %s, %s).", r.Name, r.ID, r.HumanSchedule)
	}
	it.Data = domain.MustJSON(d)
	if err := threads.New(s.store, s.bus).Update(ctx, &it); err != nil {
		if made != nil {
			// The card still says "Add": without this the next tap makes a
			// second routine.
			bg := context.WithoutCancel(ctx)
			_ = s.Delete(bg, made.ID)
			// The user never had it, so it is not among the deleted things.
			_ = s.store.PurgeMarked(bg, domain.DeletedRoutine, made.ID)
		}
		return it, nil, err
	}
	if it.Author.ID != nil {
		tell(ctx, *it.Author.ID, text)
	}
	return it, made, nil
}
