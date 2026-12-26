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

// Errors of the recovery operations.
var (
	ErrCannotRetry = errors.New("this turn cannot be tried again")
	ErrRetried     = errors.New("this turn was tried again already")
	ErrNoReset     = errors.New("it is not known when the limit starts again")
)

const (
	// resumePrefix + the id of an error item: this work is to go on, at the
	// time in the value. The entry is deleted when the turn starts.
	resumePrefix = "turn_resume:"
	// againPrefix + turn id: the running turn takes up earlier work.
	againPrefix = "turn_again:"
	// restartPrefix + turn id: a turn that a restart cut off goes on.
	restartPrefix = "turn_restart:"
	// runAgainPrefix + run id: a routine run that waits takes up the work of
	// a failed one. Without it a restart would start that work twice: once
	// as the waiting run, once from its claim.
	runAgainPrefix = "run_again:"
	settingsKey    = "turn_settings"
	// maxAttempts is how many turns may work on one input before it no
	// longer goes on by itself.
	maxAttempts = 6
)

type resumeEntry struct {
	At time.Time `json:"at"`
	By string    `json:"by"`
}

// --- settings ---

// TurnSettings returns the server-wide settings for turns that fail.
func (e *Engine) TurnSettings(ctx context.Context) domain.TurnSettings {
	var s domain.TurnSettings
	if v, err := e.Store.Setting(ctx, settingsKey); err == nil && v != "" {
		_ = json.Unmarshal([]byte(v), &s)
	}
	return s
}

// SetTurnSettings stores them. A fallback must be a brain that can run here.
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

// --- the error item ---

// turnFailed writes the error item of a turn, with what can be done about it.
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
		rec.CanRetry = false // nothing says which message it was
	}
	if f.cause == domain.CauseLimit {
		code = "limit_reached"
		if bot.Brain.Kind == runtime.BrainACP {
			text = rec.Source.Name + " has reached its plan limit."
			hint = "Wait until the limit starts again, or switch this bot to another brain."
		}
		if !f.resetsAt.IsZero() {
			rec.ResetsAt = &f.resetsAt
			loc := usertz.Location(ctx, e.Store)
			hint = "The limit starts again " + clockWords(e.cfg.Now(), f.resetsAt, loc) + ". Until then you can switch this bot to another brain."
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

// recoveryOf describes the work of a turn that ended before it was finished.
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

// canRetry says whether the input of a turn can be given to the bot again.
// A background task has its own way (RetryTask); a system notice and the
// work of a voice call are kept nowhere.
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

// --- what the user can do ---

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

// RetryTurn lets the bot go on with a turn that failed.
func (e *Engine) RetryTurn(ctx context.Context, itemID string) (domain.Item, error) {
	return e.resume(ctx, itemID, byUser)
}

// SetAutoResume turns on or off that the work of an error item goes on by
// itself when the limit starts again. Off also takes work back that waits
// for the bot to be free.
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
			return it, ErrRetried // the turn starts right now
		}
		e.dropResume(itemID)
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

// resume queues the work of an error item. It runs once: a second call gets
// ErrRetried.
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

// inputAgain rebuilds the input of a failed turn and says how to queue it.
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

// resultsAgain is the input of a turn that reads the results of tasks once more.
func (e *Engine) resultsAgain(ctx context.Context, it domain.Item) (*input, error) {
	var d domain.TaskResultsData
	_ = json.Unmarshal(it.Data, &d)
	in := &input{kind: domain.TurnByTaskResults, message: message{itemID: it.ID, seq: it.Seq, source: d.Source}, batchID: d.BatchID}
	for _, id := range d.TaskIDs {
		if t, err := e.Store.Task(ctx, id); err == nil {
			in.results = append(in.results, t)
			in.origin, in.hops = t.Origin, t.Origin.Hops
			if o := t.Origin; o.FromBotID != "" {
				in.fromBotID, in.expectsReply, in.replyToItemID = o.FromBotID, true, o.ReplyToItemID
			}
		}
	}
	if len(in.results) == 0 {
		return nil, ErrCannotRetry
	}
	return in, nil
}

// --- the turn that goes on ---

// takeUp is called when a turn starts. For one that goes on with earlier
// work it says whether it may run: exactly one turn gets the claim.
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
		// The claim of an error item stays, and resumeDue tries it again.
		// Nobody else takes that of a restart: without this turn the work
		// would be lost.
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

// sayTakeUp writes in the thread why a turn starts that nobody asked for now.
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

// runTakesUpAgain gives a waiting run that a restart put back the earlier
// work it goes on with, and its claim.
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

// dropResume takes work that waits in a queue back. resumeMu is held.
func (e *Engine) dropResume(itemID string) {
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
	// A turn in a group waits elsewhere; it finds its claim gone.
}

// endUnstartedRun ends the routine run of an input that will not start.
func (e *Engine) endUnstartedRun(in *input) {
	if in.runID != "" {
		_ = e.Store.DeleteSetting(context.Background(), runAgainPrefix+in.runID)
		e.Routines.FinishRun(context.Background(), in.runID, routines.RunResult{Cancelled: true, Reason: "Stopped before it started."})
	}
}

// giveUp opens the error item again whose work was taken out of the queue.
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

// --- going on by itself ---

func (e *Engine) pokeResume() {
	select {
	case e.resumeWake <- struct{}{}:
	default:
	}
}

// resumeLoop starts work that waits for a limit when its time has come. The
// times are in the database, so a restart does not lose them.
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
	// Item ids grow with time: the oldest work goes first.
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
