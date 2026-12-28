package pages

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/store"
)

type ActionRunner interface {
	Describe(ctx context.Context, p domain.Page, target string) (does, ref string, err error)
	Start(ctx context.Context, p domain.Page, target string) (run string, err error)
	Status(ctx context.Context, run string) (state, detail string, err error)
}

const startLostAfter = time.Minute

var ErrConfirm = errors.New("the user has not confirmed this button yet")

var ErrBusy = errors.New("this is still running")

var ErrNoAction = errors.New("this button is not on the page any more")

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
		switch r := s.runners[b.kind]; {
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
	s.pokeActions()
	ctx = context.WithoutCancel(ctx)
	run.Ref, err = s.runners[a.Kind].Start(ctx, p, a.Target)
	if err != nil {
		endRun(&run, domain.ActionFailed, err.Error())
	}
	if err := s.Store.UpdateActionRun(ctx, run); err != nil {
		return run, err
	}
	s.Bus.Publish(events.TypePageAction, run)
	return run, nil
}

func endRun(r *domain.PageActionRun, state, detail string) {
	now := domain.Now()
	r.State, r.Detail, r.FinishedAt = state, domain.Truncate(detail, 300), &now
}

func (s *Service) pokeActions() {
	select {
	case s.poke <- struct{}{}:
	default:
	}
}

func (s *Service) FollowActions(ctx context.Context) {
	failing := false
	for {
		open, err := s.CheckActions(ctx)
		if err != nil && !failing && ctx.Err() == nil {
			s.log.Error("pages: follow the buttons", "err", err)
		}
		failing = err != nil
		if open == 0 && err == nil {
			select {
			case <-ctx.Done():
				return
			case <-s.poke:
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Second):
		}
	}
}

func (s *Service) CheckActions(ctx context.Context) (open int, err error) {
	runs, err := s.Store.RunningActionRuns(ctx)
	if err != nil {
		return 0, err
	}
	var errs []error
	for _, r := range runs {
		ended, err := s.checkAction(ctx, &r)
		if ended && err == nil {
			err = s.Store.UpdateActionRun(ctx, r)
		}
		if err != nil {
			errs = append(errs, err)
		}
		if !ended || err != nil {
			open++
			continue
		}
		s.Bus.Publish(events.TypePageAction, r)
	}
	return open, errors.Join(errs...)
}

func (s *Service) checkAction(ctx context.Context, r *domain.PageActionRun) (ended bool, err error) {
	if r.Ref == "" {
		if time.Since(r.StartedAt) < startLostAfter {
			return false, nil
		}
		endRun(r, domain.ActionFailed, "The server stopped before it started.")
		return true, nil
	}
	rn := s.runners[r.Kind]
	if rn == nil {
		endRun(r, domain.ActionFailed, "The server does not know this action any more.")
		return true, nil
	}
	state, detail, err := rn.Status(ctx, r.Ref)
	switch {
	case errors.Is(err, store.ErrNotFound):
		endRun(r, domain.ActionFailed, "It was removed before it finished.")
	case err != nil:
		return false, err
	case state == domain.ActionRunning:
		return false, nil
	default:
		endRun(r, state, detail)
	}
	return true, nil
}
