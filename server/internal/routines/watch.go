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

// WatchEnv runs the checks that need a bot's world (implemented by the app).
type WatchEnv interface {
	// RunCommand runs a shell command in the bot's sandbox, in its home
	// folder, and returns its standard output. A non-zero exit is an error.
	RunCommand(ctx context.Context, botID, command string) (string, error)
	// BotHome is the bot's home folder.
	BotHome(ctx context.Context, botID string) (string, error)
	// CallTool calls a tool of one of the bot's connections through the
	// gateway (with its approvals) and returns the result as text.
	CallTool(ctx context.Context, botID, connectionID, tool string, args json.RawMessage) (string, error)
	// WebClient is base for the pages of a bot: it keeps to the websites that
	// the user chose for the bot.
	WebClient(botID string, base *http.Client) *http.Client
}

// Watch limits.
const (
	// MaxWatchFailures in a row pause a watch.
	MaxWatchFailures = 5
	// maxDiff is the longest change text a run gets.
	maxDiff         = 6000
	checkTimeout    = 2 * time.Minute
	mcpCheckTimeout = 35 * time.Minute // a tool call may wait for an approval
)

// claim marks a trigger as being checked. It returns false when it is already.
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

// startCheck starts a check of a due watch or event trigger unless one is
// running, and returns the time of the next one. That time is written first,
// so the scheduler does not start the check twice. Callers hold trigMu.
func (s *Service) startCheck(ctx context.Context, r domain.Routine, t domain.Trigger) *time.Time {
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

// checkAsk names a trigger the user wants checked now.
type checkAsk struct{ routine, trigger string }

// CheckSoon has the scheduler start a check of a watch or event trigger. The
// check may take long (a tool call can wait for an approval) and ends with
// the scheduler; its result arrives as routine.updated.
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

// CheckNow runs one check of a watch or event trigger and waits for it (tests and
// CheckSoon).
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

// check reads the source, compares it with the baseline and starts a run
// when it changed. The first check only stores the baseline.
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
	// The trigger may have changed or gone while the check ran.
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
		// No run, so the old text stays: the change is news when it is on again.
		_ = s.saveState(ctx, t)
		return
	}
	diff, added, removed := sourcetext.Diff(old, text, maxDiff)
	run := domain.RoutineRun{Trigger: domain.TriggerWatch, Detail: domain.Ptr(changeDetail(added, removed)),
		Context: "What changed in " + label + " since the last check (lines with - are gone, lines with + are new):\n" +
			outside.Wrap(label, diff)}
	if _, err := s.fire(ctx, r, run, &t, effects{seen: &text}); err != nil {
		s.log.Error("routines: fire watch", "routine", r.ID, "err", err)
	}
}

// watchFailed counts a failed check and pauses the watch after too many.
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

// readSource reads what a watch looks at, as text.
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
