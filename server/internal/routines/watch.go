package routines

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"acorn/internal/appsources"
	"acorn/internal/domain"
	"acorn/internal/outside"
	"acorn/internal/sourcetext"
)

type WatchEnv interface {
	RunCommand(ctx context.Context, botID, command string) (string, error)
	BotHome(ctx context.Context, botID string) (string, error)
	CallTool(ctx context.Context, botID, connectionID, tool string, args json.RawMessage) (string, error)
	WebClient(botID string, base *http.Client) *http.Client
}

const (
	MaxWatchFailures = 5
	maxDiff          = 6000
	checkTimeout     = 2 * time.Minute
	mcpCheckTimeout  = 35 * time.Minute
)

func (s *Service) claim(triggerID string) (release func(), ok bool) {
	s.inMu.Lock()
	defer s.inMu.Unlock()
	if s.inflight[triggerID] {
		return nil, false
	}
	s.inflight[triggerID] = true
	return func() {
		s.inMu.Lock()
		defer s.inMu.Unlock()
		delete(s.inflight, triggerID)
	}, true
}

func (s *Service) startCheckLocked(ctx context.Context, r domain.Routine, t domain.Trigger) *time.Time {
	release, ok := s.claim(t.ID)
	if !ok {
		return nil
	}
	var next time.Time
	if t.Event != nil {
		next = s.now().Add(appsources.Every(*t.Event))
	} else {
		next = s.now().Add(watchEvery(*t.Watch))
	}
	t.State.NextRunAt = &next
	if s.saveState(ctx, t) != nil {
		release()
		return nil
	}
	s.checks.Go(func() {
		defer release()
		s.checkTrigger(ctx, r, t)
	})
	return &next
}

func (s *Service) checkTrigger(ctx context.Context, r domain.Routine, t domain.Trigger) {
	if t.Event != nil {
		s.checkEvents(ctx, r, t)
		return
	}
	s.check(ctx, r, t)
}

type checkAsk struct{ routine, trigger string }

func (s *Service) CheckSoon(ctx context.Context, routineID, triggerID string) error {
	if _, err := s.store.Routine(ctx, routineID); err != nil {
		return err
	}
	select {
	case s.soon <- checkAsk{routineID, triggerID}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *Service) CheckNow(ctx context.Context, routineID, triggerID string) error {
	r, err := s.store.Routine(ctx, routineID)
	if err != nil {
		return err
	}
	t, err := s.store.RoutineTrigger(ctx, triggerID)
	if err != nil || t.RoutineID != routineID || t.Watch == nil && t.Event == nil {
		return invalid("this trigger checks nothing")
	}
	if release, ok := s.claim(t.ID); ok {
		defer release()
		s.checkTrigger(ctx, r, t)
	}
	return nil
}

func (s *Service) check(ctx context.Context, r domain.Routine, t domain.Trigger) {
	src := t.Watch.Source
	timeout := checkTimeout
	if src.Kind == domain.WatchMCP {
		timeout = mcpCheckTimeout
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	text, readErr := s.readSource(cctx, r.BotID, src)
	cancel()
	if ctx.Err() != nil {
		return
	}

	s.trigMu.Lock()
	defer s.trigMu.Unlock()
	source := sourceKey(t.Watch)
	t, err := s.store.RoutineTrigger(ctx, t.ID)
	if err != nil || t.Watch == nil || sourceKey(t.Watch) != source {
		return
	}
	if r, err = s.store.Routine(ctx, r.ID); err != nil {
		return
	}
	now := s.now()
	t.State.LastCheckAt = &now
	defer func() { s.publish(ctx, r.ID) }()
	if readErr != nil {
		s.watchFailed(ctx, r, t, readErr)
		return
	}
	t.State.LastError, t.State.Failures = nil, 0
	old, err := s.store.TriggerBaseline(ctx, t.ID)
	if err != nil {
		s.log.Error("routines: read what a watch saw", "trigger", t.ID, "err", err)
		return
	}
	label := s.sourceLabel(ctx, src)
	if first := !t.State.HasBaseline; first || sourcetext.Same(old, text) {
		t.State.HasBaseline = true
		if err := s.store.SaveTriggerCheck(ctx, t.ID, t.Paused, t.State, text, now); err != nil {
			s.log.Error("routines: save what a watch saw", "trigger", t.ID, "err", err)
			return
		}
		if !first && t.Watch.PostNoChanges {
			_ = s.enq.PostRoutineNote(ctx, r.BotID, "watch_no_change", fmt.Sprintf("%s: no changes in %s.", r.Name, label))
		}
		return
	}
	t.State.LastChangeAt = &now
	if !r.Enabled || t.Paused || s.featureOff(ctx, r) {
		_ = s.saveState(ctx, t)
		return
	}
	diff, added, removed := sourcetext.Diff(old, text, maxDiff)
	run := domain.RoutineRun{Trigger: domain.TriggerWatch, Detail: domain.Ptr(changeDetail(added, removed)),
		Context: "What changed in " + label + " since the last check (lines with - are gone, lines with + are new):\n" +
			outside.FenceWithoutMark(label, diff)}
	if _, err := s.fireLocked(ctx, r, run, &t, effects{seen: &text}); err != nil {
		s.log.Error("routines: fire watch", "routine", r.ID, "err", err)
	}
}

func (s *Service) watchFailed(ctx context.Context, r domain.Routine, t domain.Trigger, readErr error) {
	msg := domain.Truncate(strings.TrimSpace(readErr.Error()), 400)
	t.State.LastError = &msg
	t.State.Failures++
	pause := t.State.Failures >= MaxWatchFailures && !t.Paused
	if pause {
		t.Paused = true
		t.State.PausedReason = domain.Ptr(fmt.Sprintf("Paused after %d failed checks in a row. Last error: %s", t.State.Failures, msg))
	}
	if s.saveState(ctx, t) == nil && pause {
		s.tell(ctx, r, r.Name+": watch paused", *t.State.PausedReason, nil)
	}
}

func changeDetail(added, removed int) string {
	switch {
	case added > 0 && removed > 0:
		return count(added, "line") + " added, " + count(removed, "line") + " removed"
	case added > 0:
		return count(added, "line") + " added"
	}
	return count(removed, "line") + " removed"
}

func (s *Service) readSource(ctx context.Context, botID string, src domain.WatchSource) (string, error) {
	var text string
	var err error
	switch src.Kind {
	case domain.WatchURL:
		text, err = sourcetext.Page(ctx, s.env.WebClient(botID, s.client), src.URL, src.Selector)
	case domain.WatchCommand:
		text, err = s.env.RunCommand(ctx, botID, src.Command)
	case domain.WatchFile:
		var home string
		if home, err = s.env.BotHome(ctx, botID); err == nil {
			text, err = sourcetext.Path(ctx, home, src.Path)
		}
	case domain.WatchMCP:
		text, err = s.env.CallTool(ctx, botID, src.ConnectionID, src.Tool, src.Arguments)
		if err == nil {
			text = sourcetext.JSON(text)
		}
	default:
		return "", fmt.Errorf("unknown source kind %q", src.Kind)
	}
	if err != nil {
		return "", err
	}
	return sourcetext.Tidy(text, src.Contains), nil
}
