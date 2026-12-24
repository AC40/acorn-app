package pages

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sync"
	"time"

	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/store"
)

// ActionRunner is one kind of thing a page button can do ("routine",
// "message", "task"). To add a kind, implement it and call Service.AddAction: the
// kind is the key in the button's block.
type ActionRunner interface {
	// Describe checks a target as it is written on the page. does tells the
	// user what a press does; ref names the exact thing, so a button that
	// now points to something else asks the user again. An error says why the
	// button cannot run.
	Describe(ctx context.Context, p domain.Page, target string) (does, ref string, err error)
	// Start does it and returns a reference to follow the run by.
	Start(ctx context.Context, p domain.Page, target string) (run string, err error)
	// Status tells how a run goes: a domain.Action… state and, when it
	// failed, why.
	Status(ctx context.Context, run string) (state, detail string, err error)
}

type actionState struct {
	mu      sync.Mutex
	runners map[string]ActionRunner
	kinds   []string
	poke    chan struct{}
}

// ErrConfirm is returned for the first press of a button until the user has
// agreed to what it does.
var ErrConfirm = errors.New("the user has not confirmed this button yet")

// ErrBusy is returned when the button's last press still runs.
var ErrBusy = errors.New("this is still running")

// ErrNoAction is returned for a button that is not on the page (any more).
var ErrNoAction = errors.New("this button is not on the page any more")

// AddAction registers a kind of button.
func (s *Service) AddAction(kind string, r ActionRunner) {
	s.actions.mu.Lock()
	defer s.actions.mu.Unlock()
	if s.actions.runners == nil {
		s.actions.runners = map[string]ActionRunner{}
	}
	if s.actions.runners[kind] == nil {
		s.actions.kinds = append(s.actions.kinds, kind)
	}
	s.actions.runners[kind] = r
}

func (s *Service) runner(kind string) ActionRunner {
	s.actions.mu.Lock()
	defer s.actions.mu.Unlock()
	return s.actions.runners[kind]
}

// Actions lists the buttons of a page with what they do and their last run.
func (s *Service) Actions(ctx context.Context, p domain.Page) ([]domain.PageAction, error) {
	out := []domain.PageAction{}
	if p.Content == nil {
		return out, nil
	}
	bs, err := buttons(p.Format, *p.Content)
	if err != nil || len(bs) == 0 {
		return out, err
	}
	runs, err := s.Store.LatestActionRuns(ctx, p.ID)
	if err != nil {
		return out, err
	}
	agreed, err := s.Store.ConfirmedActions(ctx, p.ID)
	if err != nil {
		return out, err
	}
	for _, b := range bs {
		a := domain.PageAction{Name: b.name, Label: b.label, Kind: b.kind, Target: b.target, Primary: b.primary}
		ref := ""
		switch r := s.runner(b.kind); {
		case b.label == "":
			a.Problem = "it has no label"
		case b.kind == "":
			a.Problem = "it does not say what to do; give routine: <name>, message: <text> or task: <text>"
		case len(b.extra) > 0:
			a.Problem = fmt.Sprintf("it can do one thing, but has %s and %s", b.kind, b.extra[0])
		case r == nil:
			a.Problem = fmt.Sprintf("this server does not know the action %q", domain.Truncate(b.kind, 30))
		default:
			if a.Does, ref, err = r.Describe(ctx, p, b.target); err != nil {
				a.Problem = err.Error()
			}
		}
		sum := sha256.Sum256(fmt.Appendf(nil, "%q %q %q %q", b.name, b.label, b.kind, ref+"\x00"+b.target))
		a.Key = hex.EncodeToString(sum[:10])
		a.Confirmed = agreed[a.Key]
		if run, ok := runs[a.Key]; ok {
			a.Run = &run
		}
		out = append(out, a)
	}
	return out, nil
}

// RunAction presses a button. Only a button that is on the page now can
// run. The first press needs confirm (the user saw what it does); after that
// the user's agreement is remembered until the button does something else.
func (s *Service) RunAction(ctx context.Context, p domain.Page, key string, confirm bool) (domain.PageActionRun, error) {
	var run domain.PageActionRun
	acts, err := s.Actions(ctx, p)
	if err != nil {
		return run, err
	}
	var a *domain.PageAction
	for i := range acts {
		if acts[i].Key == key {
			a = &acts[i]
		}
	}
	switch {
	case a == nil:
		return run, ErrNoAction
	case a.Problem != "":
		return run, invalid("this button cannot run: %s", a.Problem)
	case !a.Confirmed && !confirm:
		return run, ErrConfirm
	}
	if !a.Confirmed {
		if err := s.Store.ConfirmAction(ctx, p.ID, key, domain.Now()); err != nil {
			return run, err
		}
	}
	run = domain.PageActionRun{ID: domain.NewID(), PageID: p.ID, Key: key, Kind: a.Kind, State: domain.ActionRunning, StartedAt: domain.Now()}
	if err := s.Store.StartActionRun(ctx, run); errors.Is(err, store.ErrConflict) {
		return run, ErrBusy
	} else if err != nil {
		return run, err
	}
	run.Ref, err = s.runner(a.Kind).Start(ctx, p, a.Target)
	if err != nil {
		s.endRun(&run, domain.ActionFailed, err.Error())
	}
	if err := s.Store.UpdateActionRun(ctx, run); err != nil {
		return run, err
	}
	s.publishRun(run)
	s.pokeActions()
	return run, nil
}

func (s *Service) endRun(r *domain.PageActionRun, state, detail string) {
	now := domain.Now()
	r.State, r.Detail, r.FinishedAt = state, domain.Truncate(detail, 300), &now
}

func (s *Service) publishRun(r domain.PageActionRun) {
	if s.Bus != nil {
		s.Bus.Publish(events.TypePageAction, r)
	}
}

func (s *Service) pokeCh() chan struct{} {
	s.actions.mu.Lock()
	defer s.actions.mu.Unlock()
	if s.actions.poke == nil {
		s.actions.poke = make(chan struct{}, 1)
	}
	return s.actions.poke
}

func (s *Service) pokeActions() {
	select {
	case s.pokeCh() <- struct{}{}:
	default:
	}
}

// FollowActions keeps the state of running buttons current until ctx ends.
// It looks every second while something runs and sleeps otherwise.
func (s *Service) FollowActions(ctx context.Context) {
	poke := s.pokeCh()
	for {
		if s.CheckActions(ctx) == 0 {
			select {
			case <-ctx.Done():
				return
			case <-poke:
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Second):
		}
	}
}

// CheckActions looks once at every running button and returns how many
// still run.
func (s *Service) CheckActions(ctx context.Context) int {
	runs, err := s.Store.RunningActionRuns(ctx)
	if err != nil {
		return 0
	}
	open := 0
	for _, r := range runs {
		if r.Ref == "" {
			// Start has not returned yet, or the server stopped in it.
			if time.Since(r.StartedAt) < time.Minute {
				open++
				continue
			}
			s.endRun(&r, domain.ActionFailed, "The server stopped before it started.")
		} else {
			rn := s.runner(r.Kind)
			if rn == nil {
				s.endRun(&r, domain.ActionFailed, "The server does not know this action any more.")
			} else if state, detail, err := rn.Status(ctx, r.Ref); errors.Is(err, store.ErrNotFound) {
				s.endRun(&r, domain.ActionFailed, "It was removed before it finished.")
			} else if err != nil || state == domain.ActionRunning {
				open++
				continue
			} else {
				s.endRun(&r, state, detail)
			}
		}
		if s.Store.UpdateActionRun(ctx, r) == nil {
			s.publishRun(r)
		}
	}
	return open
}
