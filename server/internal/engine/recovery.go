package engine

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"acorn/internal/bots"
	"acorn/internal/domain"
	"acorn/internal/routines"
	"acorn/internal/runtime"
	"acorn/internal/threads"
	"acorn/internal/usertz"
)

var (
	ErrCannotRetry = errors.New("this turn cannot be tried again")
	ErrRetried     = errors.New("this turn was tried again already")
	ErrNoReset     = errors.New("it is not known when the limit starts again")
)

const (
	resumePrefix   = "turn_resume:"
	againPrefix    = "turn_again:"
	restartPrefix  = "turn_restart:"
	runAgainPrefix = "run_again:"
	settingsKey    = "turn_settings"
	maxAttempts    = 6
)

type resumeEntry struct {
	At time.Time `json:"at"`
	By string    `json:"by"`
}

func (e *Engine) TurnSettings(ctx context.Context) domain.TurnSettings {
	var s domain.TurnSettings
	if v, err := e.Store.Setting(ctx, settingsKey); err == nil && v != "" {
		_ = json.Unmarshal([]byte(v), &s)
	}
	return s
}

func (e *Engine) SetTurnSettings(ctx context.Context, s domain.TurnSettings) error {
	if s.Fallback != nil {
		if err := s.Fallback.Check(); err != nil {
			return fmt.Errorf("%w: %w", bots.ErrInvalid, err)
		}
		if !e.CanRun(*s.Fallback) {
			return ErrNoRuntime
		}
	}
	return e.Store.SetSetting(ctx, settingsKey, string(domain.MustJSON(s)))
}

func (a *actor) turnFailed(ctx context.Context, bot domain.Bot, t *turnState, in *input, err error) {
	e := a.e
	f := e.classify(ctx, err, bot.Brain)
	code, hint := "turn_failed", "Try again. If it keeps failing, check the brain in the bot's settings."
	var be *brainError
	if errors.As(err, &be) {
		code = "brain_unavailable"
		hint = "Open Settings › Brains to install or sign in to this brain, or switch this bot to another brain."
	}
	var ue runtime.UserError
	if errors.As(err, &ue) {
		code, hint = cmp.Or(ue.UserCode(), code), cmp.Or(ue.UserHint(), hint)
	}
	text := humanError(err)
	rec := a.recoveryOf(ctx, bot, t.id, in, f.cause)
	rec.Spending = e.spendingStop(ctx, bot, err)
	if errors.Is(err, errNoRecord) {
		rec.CanRetry = false
	}
	if f.cause == domain.CauseLimit {
		code = "limit_reached"
		if bot.Brain.Kind == runtime.BrainACP {
			text = rec.Source.Name + " has reached its plan limit."
			hint = "Wait until the limit starts again, or switch this bot to another brain."
		}
	}
	if at := e.firstReset(ctx, bot, t.own, f); !at.IsZero() {
		rec.ResetsAt = &at
		starts := "The limit starts again " + clockWords(e.cfg.Now(), at, usertz.Location(ctx, e.Store)) + "."
		if f.cause == domain.CauseLimit {
			hint = starts + " Until then you can switch this bot to another brain."
		} else {
			hint = strings.TrimSpace(hint + " " + starts)
		}
	}
	if t.fallbackNote != "" {
		rec.Note = t.fallbackNote
		hint = strings.TrimSpace(t.fallbackNote + " " + hint)
	}
	it := domain.Item{ID: domain.NewID(), ThreadID: bot.ThreadID, TurnID: &t.id, Kind: domain.KindError, Author: threads.SystemAuthor(),
		Status: domain.ItemDone, Text: &text}
	wants := in.again != nil && in.again.Auto || e.TurnSettings(ctx).AutoResume
	if rec.CanRetry && rec.ResetsAt != nil && wants && len(rec.Turns) < maxAttempts {
		at := e.resumeTime(*rec.ResetsAt)
		if e.putResume(ctx, it.ID, at, byAuto) == nil {
			rec.State, rec.ResumeAt = domain.RecoveryWaiting, &at
		}
	}
	it.Data = domain.MustJSON(domain.ErrorData{Code: code, Hint: hint, Recovery: &rec})
	if err := e.Writer.Create(ctx, &it); err != nil {
		_, _ = e.Store.TakeSetting(ctx, resumePrefix+it.ID)
	}
	e.pokeResume()
}

func (e *Engine) firstReset(ctx context.Context, bot domain.Bot, own domain.Brain, f failure) time.Time {
	other := &own
	if brainEqual(bot.Brain, own) {
		if _, helps := fallbackCauses[f.cause]; !helps || f.cause == domain.CauseSpending {
			return f.resetsAt
		}
		if other = e.FallbackOf(ctx, bot); other == nil {
			return f.resetsAt
		}
	}
	if o, out := e.outNow(ctx, bot.ID, *other); out && o.Known && (f.resetsAt.IsZero() || o.Until.Before(f.resetsAt)) {
		return o.Until
	}
	return f.resetsAt
}

func (a *actor) recoveryOf(ctx context.Context, bot domain.Bot, turnID string, in *input, cause string) domain.Recovery {
	rec := domain.Recovery{Cause: cause, State: domain.RecoveryOpen, BotID: bot.ID, Brain: bot.Brain, Source: a.e.sourceOf(ctx, bot.Brain)}
	if in.again != nil {
		rec.Turns = slices.Clone(in.again.Turns)
	}
	if !slices.Contains(rec.Turns, turnID) {
		rec.Turns = append(rec.Turns, turnID)
	}
	w := a.e.workOf(ctx, bot.ThreadID, rec.Turns)
	rec.Ran, rec.Actions, rec.Unclear = len(w.ran), titles(w.ran), titles(w.unclear)
	if in.runID != "" && in.routine != nil {
		rec.Routine = &domain.AnswerRoutine{ID: in.routine.ID, Name: in.routine.Name}
	}
	rec.CanRetry = a.e.canRetry(a.TaskID(), in)
	return rec
}

func (e *Engine) canRetry(taskID string, in *input) bool {
	if taskID != "" || in.itemID == "" || in.callTask {
		return false
	}
	switch in.kind {
	case domain.TurnByUser, domain.TurnByBot, domain.TurnByGroup:
		return true
	case domain.TurnByRoutine:
		return in.runID != ""
	case domain.TurnByTaskResults:
		return in.runID == ""
	}
	return false
}

func (e *Engine) resumeTime(reset time.Time) time.Time {
	if now := e.cfg.Now(); reset.Before(now) {
		reset = now
	}
	return reset.Add(e.cfg.ResumeDelay).UTC()
}

func (e *Engine) putResume(ctx context.Context, itemID string, at time.Time, by string) error {
	return e.Store.SetSetting(ctx, resumePrefix+itemID, string(domain.MustJSON(resumeEntry{At: at, By: by})))
}

func (e *Engine) recoveryItem(ctx context.Context, itemID string) (domain.Item, domain.ErrorData, error) {
	var d domain.ErrorData
	it, err := e.Store.Item(ctx, itemID)
	if err != nil {
		return it, d, err
	}
	_ = json.Unmarshal(it.Data, &d)
	if it.Kind != domain.KindError || d.Recovery == nil {
		return it, d, ErrCannotRetry
	}
	return it, d, nil
}

func (e *Engine) saveRecovery(ctx context.Context, it *domain.Item, d domain.ErrorData) error {
	it.Data = domain.MustJSON(d)
	return e.Writer.Update(ctx, it)
}

func (e *Engine) RetryTurn(ctx context.Context, itemID string) (domain.Item, error) {
	return e.resume(ctx, itemID, byUser)
}

func (e *Engine) SetAutoResume(ctx context.Context, itemID string, on bool) (domain.Item, error) {
	e.resumeMu.Lock()
	defer e.resumeMu.Unlock()
	it, d, err := e.recoveryItem(ctx, itemID)
	if err != nil {
		return it, err
	}
	r := d.Recovery
	switch {
	case r.State == domain.RecoveryResumed:
		return it, ErrRetried
	case !on && r.State != domain.RecoveryOpen:
		if taken, _ := e.Store.TakeSetting(ctx, resumePrefix+itemID); !taken {
			return it, ErrRetried
		}
		e.dropResumeLocked(itemID)
		r.State, r.ResumeAt = domain.RecoveryOpen, nil
	case on && r.State == domain.RecoveryOpen:
		if !r.CanRetry {
			return it, ErrCannotRetry
		}
		if r.ResetsAt == nil {
			return it, ErrNoReset
		}
		at := e.resumeTime(*r.ResetsAt)
		if err := e.putResume(ctx, itemID, at, byAuto); err != nil {
			return it, err
		}
		r.State, r.ResumeAt = domain.RecoveryWaiting, &at
	default:
		return it, nil
	}
	err = e.saveRecovery(ctx, &it, d)
	e.pokeResume()
	return it, err
}

func (e *Engine) resume(ctx context.Context, itemID, by string) (domain.Item, error) {
	e.resumeMu.Lock()
	defer e.resumeMu.Unlock()
	it, d, err := e.recoveryItem(ctx, itemID)
	if err != nil {
		return it, err
	}
	r := d.Recovery
	switch {
	case !r.CanRetry:
		return it, ErrCannotRetry
	case r.State == domain.RecoveryResumed, e.resuming[itemID] != nil:
		return it, ErrRetried
	}
	c := &continuation{Turns: r.Turns, Why: whyText(r.Cause, by), By: by, Item: itemID, Auto: r.State == domain.RecoveryWaiting || by == byAuto,
		claim: resumePrefix + itemID}
	in, start, err := e.inputAgain(ctx, it, *r)
	if err != nil {
		_, _ = e.Store.TakeSetting(ctx, c.claim)
		r.CanRetry, r.State, r.ResumeAt = false, domain.RecoveryOpen, nil
		_ = e.saveRecovery(ctx, &it, d)
		return it, err
	}
	if err := e.putResume(ctx, itemID, e.cfg.Now(), by); err != nil {
		return it, err
	}
	r.State, r.ResumeAt = domain.RecoveryQueued, nil
	if err := e.saveRecovery(ctx, &it, d); err != nil {
		return it, err
	}
	in.again = c
	e.resuming[itemID] = in
	if err := start(in); err != nil {
		delete(e.resuming, itemID)
		_, _ = e.Store.TakeSetting(ctx, c.claim)
		r.State = domain.RecoveryOpen
		_ = e.saveRecovery(ctx, &it, d)
		return it, err
	}
	return it, nil
}

func whyText(cause, by string) string {
	switch {
	case by == byRestart || cause == domain.CauseInterrupted:
		return "the server was restarted"
	case cause == domain.CauseSpending:
		return "the user's spending limit was reached; they let you go on"
	case cause == domain.CauseLimit && by == byAuto:
		return "the usage limit was reached; it is over now"
	case cause == domain.CauseLimit:
		return "the usage limit was reached"
	}
	return "an error came up"
}

func (e *Engine) inputAgain(ctx context.Context, errItem domain.Item, r domain.Recovery) (*input, func(*input) error, error) {
	turn, err := e.Store.Turn(ctx, r.Turns[len(r.Turns)-1])
	if err != nil {
		return nil, nil, ErrCannotRetry
	}
	it, err := e.Store.Item(ctx, turn.InputItemID)
	if err != nil {
		return nil, nil, ErrCannotRetry
	}
	if turn.Trigger == domain.TurnByRoutine {
		var d domain.RoutineRunData
		_ = json.Unmarshal(it.Data, &d)
		if d.RunID == "" {
			return nil, nil, ErrCannotRetry
		}
		return &input{kind: domain.TurnByRoutine}, func(in *input) error {
			_, err := e.Routines.RetryRun(ctx, d.RunID, func(id string) { e.runsAgain.Store(id, in.again) })
			return err
		}, nil
	}
	if g, err := e.Store.GroupByThread(ctx, turn.ThreadID); err == nil {
		in := &input{kind: domain.TurnByGroup, message: userMessage(it), groupID: g.ID, groupReason: reasonMention}
		if turn.Trigger == domain.TurnByTaskResults {
			if in, err = e.resultsAgain(ctx, it); err != nil {
				return nil, nil, err
			}
			in.groupID = g.ID
		}
		if !g.Has(turn.BotID) {
			return nil, nil, ErrCannotRetry
		}
		return in, func(in *input) error {
			e.groupRunnerFor(g.ID).enqueue(&groupMsg{message: message{itemID: it.ID, seq: it.Seq}, botID: turn.BotID, direct: in})
			return nil
		}, nil
	}
	if _, err := e.Store.Bot(ctx, turn.BotID); err != nil {
		return nil, nil, ErrCannotRetry
	}
	session := domain.ChatSession(turn.BotID)
	if s, err := e.Store.SideByThread(ctx, turn.ThreadID); err == nil {
		session = domain.SideSession(s.BotID, s.ID)
	} else if _, err := e.Store.BotByThread(ctx, turn.ThreadID); err != nil {
		return nil, nil, ErrCannotRetry
	}
	start := func(in *input) error { e.actorFor(session).enqueue(in); return nil }
	if turn.Trigger == domain.TurnByTaskResults {
		in, err := e.resultsAgain(ctx, it)
		return in, start, err
	}
	in, ok := inputFromItem(it)
	if !ok {
		return nil, nil, ErrCannotRetry
	}
	return in, start, nil
}

func (e *Engine) resultsAgain(ctx context.Context, it domain.Item) (*input, error) {
	var d domain.TaskResultsData
	_ = json.Unmarshal(it.Data, &d)
	in := &input{kind: domain.TurnByTaskResults, message: message{itemID: it.ID, seq: it.Seq, source: d.Source}, batchID: d.BatchID}
	for _, id := range d.TaskIDs {
		if t, err := e.Store.Task(ctx, id); err == nil {
			in.results = append(in.results, t)
			in.origin, in.hops = t.Origin, t.Origin.Hops
		}
	}
	if len(in.results) == 0 {
		return nil, ErrCannotRetry
	}
	return in, nil
}

func (a *actor) takeUp(ctx context.Context, in *input) bool {
	c := in.again
	if c == nil || c.claim == "" {
		return true
	}
	e := a.e
	e.resumeMu.Lock()
	defer e.resumeMu.Unlock()
	if c.Item != "" {
		delete(e.resuming, c.Item)
	}
	if in.runID != "" {
		_ = e.Store.DeleteSetting(ctx, runAgainPrefix+in.runID)
	}
	taken, err := e.Store.TakeSetting(ctx, c.claim)
	if err != nil {
		e.Log.Error("engine: take a claim", "claim", c.claim, "err", err)
		return c.Item == ""
	}
	if !taken {
		return false
	}
	if c.Item != "" {
		if it, d, err := e.recoveryItem(ctx, c.Item); err == nil {
			d.Recovery.State, d.Recovery.ResumeAt = domain.RecoveryResumed, nil
			_ = e.saveRecovery(ctx, &it, d)
		}
	}
	return true
}

func (a *actor) sayTakeUp(ctx context.Context, bot domain.Bot, turnID string, in *input) {
	c := in.again
	if c == nil {
		return
	}
	_ = a.e.Store.SetSetting(ctx, againPrefix+turnID, string(domain.MustJSON(c)))
	switch c.By {
	case byAuto:
		a.writeSystem(ctx, bot, turnID, "info", "resumed", "The limit is over. "+bot.Name+" goes on where it stopped.")
	case byRestart:
		text := "The server restarted. " + bot.Name + " goes on where it stopped."
		if n := len(a.e.workOf(ctx, bot.ThreadID, c.Turns).ran); n == 1 {
			text += " One action had already run and is not repeated."
		} else if n > 1 {
			text += " " + strconv.Itoa(n) + " actions had already run and are not repeated."
		}
		a.writeSystem(ctx, bot, turnID, "info", "restarted", text)
	}
}

func (e *Engine) runTakesUpAgain(ctx context.Context, in *input) {
	v, err := e.Store.Setting(ctx, runAgainPrefix+in.runID)
	if err != nil || v == "" {
		return
	}
	var c continuation
	if json.Unmarshal([]byte(v), &c) != nil || c.Item == "" {
		return
	}
	c.claim = resumePrefix + c.Item
	in.again = &c
	e.resumeMu.Lock()
	e.resuming[c.Item] = in
	e.resumeMu.Unlock()
}

func (e *Engine) dropResumeLocked(itemID string) {
	in := e.resuming[itemID]
	delete(e.resuming, itemID)
	if in == nil {
		return
	}
	e.mu.Lock()
	var actors []*actor
	for _, a := range e.actors {
		actors = append(actors, a)
	}
	e.mu.Unlock()
	for _, a := range actors {
		a.mu.Lock()
		i := slices.Index(a.queue, in)
		if i >= 0 {
			a.queue = slices.Delete(a.queue, i, i+1)
		}
		a.mu.Unlock()
		if i >= 0 {
			in.finish(turnOutcome{})
			a.publishStatus()
			e.endUnstartedRun(in)
			return
		}
	}
}

func (e *Engine) endUnstartedRun(in *input) {
	if in.runID != "" {
		_ = e.Store.DeleteSetting(context.Background(), runAgainPrefix+in.runID)
		e.Routines.FinishRun(context.Background(), in.runID, routines.RunResult{Cancelled: true, Reason: "Stopped before it started."})
	}
}

func (e *Engine) giveUp(ctx context.Context, in *input) {
	if in.again == nil || in.again.Item == "" {
		return
	}
	e.resumeMu.Lock()
	defer e.resumeMu.Unlock()
	delete(e.resuming, in.again.Item)
	_ = e.Store.DeleteSetting(ctx, runAgainPrefix+in.runID)
	_, _ = e.Store.TakeSetting(ctx, in.again.claim)
	if it, d, err := e.recoveryItem(ctx, in.again.Item); err == nil {
		d.Recovery.State, d.Recovery.ResumeAt = domain.RecoveryOpen, nil
		_ = e.saveRecovery(ctx, &it, d)
	}
}

func (e *Engine) pokeResume() {
	select {
	case e.resumeWake <- struct{}{}:
	default:
	}
}

func (e *Engine) resumeLoop(ctx context.Context) {
	t := time.NewTimer(e.cfg.ResumeStart)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-e.resumeWake:
		case <-t.C:
		}
		t.Reset(e.resumeDue(ctx))
	}
}

// resumeDue starts what is due and returns how long to wait. The clock is
// looked at every minute, because it may jump (the machine slept).
func (e *Engine) resumeDue(ctx context.Context) time.Duration {
	wait := time.Minute
	all, err := e.Store.SettingsWithPrefix(ctx, resumePrefix)
	if err != nil {
		return wait
	}
	now := e.cfg.Now()
	type due struct {
		id string
		resumeEntry
	}
	var ready []due
	for k, v := range all {
		var r resumeEntry
		_ = json.Unmarshal([]byte(v), &r)
		if d := r.At.Sub(now); d > 0 {
			wait = min(wait, d)
			continue
		}
		ready = append(ready, due{strings.TrimPrefix(k, resumePrefix), r})
	}
	slices.SortFunc(ready, func(x, y due) int { return cmp.Or(x.At.Compare(y.At), strings.Compare(x.id, y.id)) })
	for _, d := range ready {
		e.resumeMu.Lock()
		queued := e.resuming[d.id] != nil
		e.resumeMu.Unlock()
		if queued {
			continue
		}
		if _, err := e.resume(ctx, d.id, cmp.Or(d.By, byAuto)); err != nil && !errors.Is(err, ErrRetried) {
			e.Log.Warn("engine: could not go on with a turn", "item", d.id, "err", err)
			_, _ = e.Store.TakeSetting(ctx, resumePrefix+d.id)
		}
	}
	return max(wait, 10*time.Millisecond)
}
