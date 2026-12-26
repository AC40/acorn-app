package engine

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"acorn/internal/acp"
	"acorn/internal/approvals"
	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/routines"
	"acorn/internal/runtime"
	"acorn/internal/threads"
	"acorn/internal/usage"
)

// turnEnd says how a turn ended.
type turnEnd int

const (
	turnNotRun    turnEnd = iota // it never began
	turnCompleted                // the brain came to its end
	turnFailed                   // an error ended it
	turnStopped                  // the user or the brain broke it off
	// turnCut: the stop of the server ended it. It stays a running turn in the
	// store, so that the next start goes on with it (restart.go).
	turnCut
)

// status is the word that the store and the clients have for the end.
func (e turnEnd) status() domain.TurnStatus {
	switch e {
	case turnCompleted:
		return domain.TurnCompleted
	case turnFailed:
		return domain.TurnError
	}
	return domain.TurnCancelled
}

// errNoRecord: a turn that the store does not know is not found by a restart,
// so no brain works in it.
var errNoRecord = errors.New("the turn could not be saved, so the bot did not start")

// runTurn runs one input to completion.
func (a *actor) runTurn(in *input) {
	var out turnOutcome
	defer func() { in.finish(out) }()
	bot, ok := a.botFor(in)
	if !ok {
		return
	}
	ctx, stop := context.WithCancel(a.ctx)
	defer stop()
	start := a.e.cfg.Now()
	t, err := a.openTurn(ctx, stop, &bot, in, start)
	if a.isChat() && a.e.cfg.FreeAfter > 0 {
		defer time.AfterFunc(a.e.cfg.FreeAfter, a.publishStatus).Stop() // BotStatus.Free
	}
	var res runtime.TurnResult
	if err == nil {
		res, err = a.promptOrFallback(ctx, &bot, in, t)
	}
	out = a.endOf(t, res, err)
	a.closeTurn(bot, in, t, res.StopReason, &out, start)
	a.afterTurn(bot, in, t, out)
}

// botFor is the bot as this session runs it for the input: with the thread it
// writes into and the brain that works. It is false when there is nothing to
// run (any more).
func (a *actor) botFor(in *input) (domain.Bot, bool) {
	e, ctx := a.e, a.ctx
	bot, err := e.Store.Bot(ctx, a.BotID)
	if err != nil {
		return bot, false // bot deleted
	}
	if a.GroupID() != "" {
		// A session in a group writes into the group's thread.
		g, err := e.Store.Group(ctx, a.GroupID())
		if err != nil || !g.Has(bot.ID) {
			return bot, false // group deleted or bot no longer in it
		}
		bot.ThreadID = g.ThreadID
	}
	if a.Kind == domain.SessionSide {
		s, err := e.Store.Side(ctx, a.ID)
		if err != nil {
			return bot, false // closed
		}
		bot.ThreadID = s.ThreadID
	}
	if !a.takeUp(ctx, in) {
		e.endUnstartedRun(in)
		return bot, false // it was taken back
	}
	bot.Brain = a.brainFor(bot, in)
	if a.TaskID() != "" {
		if bot, err = e.taskBot(ctx, bot, a.TaskID()); err != nil {
			return bot, false // task deleted
		}
	}
	// Results that are tried again count, also when they were read before.
	if in.kind == domain.TurnByTaskResults && (in.again == nil || len(in.results) == 0) {
		if in.results = e.collectResults(ctx, bot, in); len(in.results) == 0 && !e.openWork(ctx, in, "") {
			e.dropWake(ctx, in)
			return bot, false // an earlier turn read them already
		}
	}
	return bot, true
}

// openTurn books the turn and shows it. promptCtx ends when the turn is stopped.
// The turn is open also when there is an error: then it only has to end.
func (a *actor) openTurn(promptCtx context.Context, stop context.CancelFunc, bot *domain.Bot, in *input, start time.Time) (*turnState, error) {
	e, ctx := a.e, a.ctx
	turnID := in.turnID
	if turnID == "" {
		turnID = domain.NewID()
	}
	in.runTurn = turnID
	unsaved := e.Store.CreateTurn(ctx, domain.Turn{ID: turnID, ThreadID: bot.ThreadID, BotID: bot.ID, Trigger: in.kind,
		Status: domain.TurnRunning, Brain: bot.Brain, InputItemID: in.itemID, StartedAt: start})
	if unsaved != nil {
		if !errors.Is(unsaved, context.Canceled) {
			e.Log.Error("engine: a turn was not saved", "bot", bot.ID, "err", unsaved)
		}
		unsaved = errNoRecord
	}
	if a.isFront() {
		e.noteFront(ctx, bot.ID, turnID)
	}
	a.startItem(ctx, in, turnID)
	a.chooseBrain(ctx, bot, turnID, in)
	permCtx, permStop := context.WithCancel(promptCtx)
	host := &turnHost{a: a, bot: *bot, turnID: turnID, ctx: permCtx, tools: map[string]*toolCall{}}
	if in.runID != "" {
		// A routine may answer with the sentinel; it must never reach the user.
		host.filter = &sentinelFilter{}
		host.kept = e.isKept(in.routine)
		if r := in.routine; r != nil {
			host.quiet = r.Notify == domain.NotifyOnFindings || host.kept && r.Notify == domain.NotifyNever
			if a.RoutineID() != "" {
				host.routine = &domain.AnswerRoutine{ID: r.ID, Name: r.Name}
			}
		}
	}
	t := &turnState{id: turnID, in: in, started: time.Now(), host: host, permStop: permStop, stop: stop, over: make(chan struct{})}

	a.mu.Lock()
	t.cancelled = in.stopped
	a.turn = t
	a.state, a.detail, a.doing = domain.StateThinking, nil, ""
	a.mu.Unlock()
	if l, _ := e.tasks.peek(a.TaskID()); l.stopBy != "" {
		a.cancelTurn() // StopTask came before there was a turn to stop
	}
	a.publishStatus()
	e.logTurnStart(*bot, turnID, in)
	e.Bus.Publish(events.TypeTurnStarted, map[string]any{"threadId": bot.ThreadID, "botId": bot.ID, "turnId": turnID, "trigger": in.kind,
		"inputItemId": in.itemID, "forUser": !in.origin.Owes()})
	a.sayTakeUp(ctx, *bot, turnID, in)
	go a.keepFree() // messages can wait behind it already
	a.markInput(ctx, *bot, in, turnID)
	return t, unsaved
}

// startItem takes the message that starts the turn out of the queue of the
// thread. In a group several turns answer one message; the first one starts it.
func (a *actor) startItem(ctx context.Context, in *input, turnID string) {
	if in.itemID == "" {
		return
	}
	it, err := a.e.Store.Item(ctx, in.itemID)
	if err != nil || it.Status != domain.ItemQueued {
		return
	}
	it.Status, it.TurnID = domain.ItemDone, &turnID
	if in.kind == domain.TurnByTaskResults && len(in.results) > 0 {
		d := resultsData(in.batchID, in.origin, in.routine, in.results)
		it.Data, it.Text = domain.MustJSON(d), domain.Ptr(resultsLine(d))
	}
	if in.kind == domain.TurnByUser || in.kind == domain.TurnByGroup || in.kind == domain.TurnByTaskResults {
		// A message that waited shows where its turn starts.
		if moved, _ := a.e.Store.MoveItemToEnd(ctx, &it); moved {
			in.seq = it.Seq // the handoff takes everything before it
		}
	}
	if err := a.e.Writer.Update(ctx, &it); err != nil {
		a.e.Log.Warn("engine: a message still shows as waiting", "item", it.ID, "err", err)
	}
}

// endOf says how the turn ended.
func (a *actor) endOf(t *turnState, res runtime.TurnResult, err error) turnOutcome {
	byHand := a.stopped(t)
	down := a.ctx.Err() != nil
	stopped := byHand || res.StopReason == runtime.StopCancelled
	if errors.Is(err, context.Canceled) && (stopped || down) {
		err, stopped = nil, true
	}
	out := turnOutcome{end: turnCompleted, final: strings.TrimSpace(res.FinalText)}
	switch {
	case down && !byHand && (stopped || err != nil):
		out.end = turnCut
	case err != nil:
		out.end, out.err = turnFailed, err
	case stopped:
		out.end = turnStopped
	}
	return out
}

// closeTurn writes the end of the turn, books what it read and shows the bot
// as idle. It completes the answer of the outcome.
func (a *actor) closeTurn(bot domain.Bot, in *input, t *turnState, stopReason string, out *turnOutcome, start time.Time) {
	e, host := a.e, t.host
	ctx := a.ctx
	if out.end != turnCut {
		ctx = context.WithoutCancel(ctx) // it did end; a stop of the server now changes nothing
	}
	host.finish(out.end == turnStopped || out.end == turnCut)
	if a.isFront() {
		// The chat goes on with what was said here.
		e.Approvals.PassMarks(ctx, a.Session, domain.ChatSession(bot.ID), bot.ID)
	}
	if u := host.turnUsage(); u != nil {
		// Also for failed turns: the calls before the failure were paid for.
		a.recordUsage(ctx, bot, t.id, in.routine, *u)
	}

	errText := ""
	switch out.end {
	case turnFailed:
		errText = out.err.Error()
		a.turnFailed(ctx, bot, t, in, out.err)
		a.closeRuntime() // it may be broken; the next turn starts fresh
	case turnStopped:
		a.writeSystem(ctx, bot, t.id, "info", "cancelled", "Stopped.")
		host.writeSummary(ctx, e.cfg.Now().Sub(start), domain.ItemCancelled)
	case turnCompleted:
		if !t.noHandoff {
			a.rtHolds = true
		}
		if text := stopReasonText(stopReason); text != "" {
			a.writeSystem(ctx, bot, t.id, "warning", stopReason, text)
		}
		host.writeSummary(ctx, e.cfg.Now().Sub(start), domain.ItemDone)
	}
	if out.end != turnCut {
		if err := e.Store.FinishTurn(ctx, t.id, out.end.status(), errText, e.cfg.Now()); err != nil {
			e.Log.Error("engine: the end of a turn was not saved; the next start goes on with it", "turn", t.id, "err", err)
		}
		if in.again != nil {
			_ = e.Store.DeleteSetting(ctx, againPrefix+t.id)
		}
	}

	last := strings.TrimSpace(host.lastAssistantText())
	if a.TaskID() != "" {
		// The result is the last message, without remarks made on the way.
		out.final = cmp.Or(last, out.final)
	} else {
		out.final = cmp.Or(out.final, last)
		nothing := strings.Contains(out.final, routines.NothingToReport)
		if !nothing && host.sentinelSeen() {
			nothing, out.final = true, routines.NothingToReport
		}
		if out.end == turnCompleted && host.quiet && in.routine.Notify == domain.NotifyOnFindings && out.final != "" && !nothing {
			// The run found something: its answer now counts as a new message.
			host.unquietLast(ctx)
		}
	}

	// Results count as read before the bot shows as idle. A turn that a stop
	// of the server broke off has not read them.
	down := a.ctx.Err() != nil
	read := out.end == turnCompleted || out.end == turnStopped && !down
	if in.kind == domain.TurnByTaskResults && (read || out.end == turnFailed && !down && in.origin.Owes()) {
		e.markDelivered(context.WithoutCancel(ctx), in.results)
	}
	if read {
		e.markDelivered(context.WithoutCancel(ctx), in.told)
	}

	a.mu.Lock()
	a.turn = nil
	a.doing = ""
	a.state, a.detail = domain.StateIdle, nil
	if out.end == turnFailed {
		a.state, a.detail = domain.StateError, domain.Ptr(humanError(out.err))
	}
	a.mu.Unlock()
	close(t.over)
	a.publishStatus()
	e.logTurnEnd(bot, t.id, out.end.status(), e.cfg.Now().Sub(start), out.err)
	e.Bus.Publish(events.TypeTurnCompleted, map[string]any{"threadId": bot.ThreadID, "botId": bot.ID, "turnId": t.id,
		"trigger": in.kind, "status": out.end.status(), "inputItemId": in.itemID})
}

// afterTurn hands the outcome to whoever waits for it: the owner of the task,
// the routine, or the bot that asked.
func (a *actor) afterTurn(bot domain.Bot, in *input, t *turnState, out turnOutcome) {
	e, ctx := a.e, a.ctx
	if a.isChat() || a.isFront() {
		if a.isChat() {
			e.flushContext(ctx, bot.ID)
		}
		if b, err := e.Store.Bot(ctx, bot.ID); err == nil {
			e.Decorate(&b)
			e.Bus.Publish(events.TypeBotUpdated, b)
		}
	}
	if a.TaskID() != "" {
		e.taskTurnEnded(a, out)
		return
	}
	final, reason, sorry := out.final, "", ""
	switch out.end {
	case turnCut:
		return // the next start goes on with it
	case turnFailed:
		reason = humanError(out.err)
		sorry = "(I could not answer: " + reason + ")"
	case turnStopped:
		sorry = "(My turn was stopped before I could answer.)"
	case turnCompleted:
		if e.openWork(ctx, in, t.id) {
			return // background tasks still work on it: the turn with their results answers
		}
		if a.RoutineID() != "" {
			final = e.noteBeside(ctx, bot, in, t.host, final)
		}
		if e.cfg.Kept != nil && a.isChat() && in.kind == domain.TurnByUser && final != "" {
			e.cfg.Kept.Answered(ctx, bot.ID, final)
		}
	}
	if in.runID != "" {
		_, atLimit := spendingOut(out.err)
		e.Routines.FinishRun(ctx, in.runID, routines.RunResult{OK: out.end == turnCompleted, Cancelled: out.end == turnStopped, Held: atLimit, Reason: reason,
			FinalText: final, ItemID: domain.StrPtr(in.itemID), Notified: t.host.toolSucceeded("acorn", "notify_user"), Told: t.host.toldUser()})
	}
	a.mu.Lock()
	replied := in.replied
	a.mu.Unlock()
	if reply := cmp.Or(sorry, final); in.expectsReply && !replied && in.fromBotID != "" && reply != "" {
		if err := e.deliverReply(ctx, bot, in.fromBotID, reply, in.replyToItemID, in.itemID, in.hops+1); err != nil {
			e.Log.Warn("engine: a reply to a bot was not delivered", "from", bot.ID, "to", in.fromBotID, "err", err)
		}
	}
}

// stopReasonText tells the user why a turn that completed says no more ("" =
// it came to its own end).
func stopReasonText(r string) string {
	switch r {
	case runtime.StopMaxTokens:
		return "The answer was cut off because it reached the length limit."
	case runtime.StopMaxTurnRequests:
		return "The turn stopped because it reached the step limit."
	case runtime.StopRefusal:
		return "The brain refused to continue."
	}
	return ""
}

// prompt makes sure a runtime runs and sends the turn.
func (a *actor) prompt(ctx context.Context, bot domain.Bot, in *input, t *turnState) (runtime.TurnResult, error) {
	if err := a.ensureRuntime(ctx, bot); err != nil {
		return runtime.TurnResult{}, &brainError{err: err, brain: bot.Brain}
	}
	a.mu.Lock()
	t.rt = a.rt
	cancelled := t.cancelled
	a.mu.Unlock()
	a.publishStatus() // canSteer is known now
	if cancelled {
		return runtime.TurnResult{StopReason: runtime.StopCancelled}, nil
	}
	if in.kind == domain.TurnByGroup {
		in.groupFresh = !a.rtHolds // a new session gets the longer stretch of the group
	}
	in.taskFresh = !a.rtHolds
	if a.isChat() && !isSlashCommand(bot, in) {
		a.e.readCall(ctx, bot, in, a.rtHolds)
	}
	in.front = a.isFront()
	if in.kind == domain.TurnByRoutine && a.e.isKept(in.routine) {
		var err error
		if in.kept, err = a.e.cfg.Kept.RunContext(ctx, bot, *in.routine, in.runTurn); err != nil {
			return runtime.TurnResult{}, fmt.Errorf("Acorn could not read what this run needs: %w", err)
		}
	}
	content, told := a.e.promptContent(ctx, bot, in)
	req := runtime.PromptRequest{Content: a.addBesideNews(ctx, bot, in, a.addKeptNews(ctx, bot, in, content))}
	req.Content = a.addFrontTalk(ctx, bot, in, req.Content)
	req.Content = a.e.addContinuation(ctx, bot, in, req.Content)
	req.Content = a.addApart(ctx, bot, in, req.Content)
	if a.isFront() && len(req.Content) > 0 {
		req.Content = slices.Clone(req.Content)
		req.Content[0].Text = a.frontNote(ctx, bot, in) + req.Content[0].Text
	}
	upTo := in.seq
	if in.again != nil {
		upTo = 0 // what happened since the message came belongs to it
	}
	switch {
	case a.rtHolds:
		if in.gap > 0 && len(req.Content) > 0 && !isSlashCommand(bot, in) {
			req.Content[0].Text = a.e.gapText(ctx, bot, in.gap, in.seq) + req.Content[0].Text
			in.gap = 0
		}
	case a.isFront():
		a.markTranscript(ctx, bot)
		req.Handoff = a.e.buildHandoff(ctx, bot, upTo)
	case a.Kind == domain.SessionSide:
		req.Handoff = a.e.sideHandoff(ctx, bot, upTo)
	case a.RoutineID() != "":
		// A run beside the chat starts from its prompt alone.
	case a.GroupID() != "":
		// A group turn carries the group's recent messages itself.
	case isSlashCommand(bot, in):
		// A slash command must reach the agent unchanged; the handoff waits
		// for the next turn.
		t.noHandoff = true
	default:
		a.markTranscript(ctx, bot)
		req.Handoff = a.e.buildHandoff(ctx, bot, upTo)
		if a.isChat() && len(req.Content) > 0 {
			req.Content[0].Text = a.e.freshNote(ctx, bot) + req.Content[0].Text
		}
	}
	// Known from the start of the turn: a message that joins it must not tell the
	// same reactions again.
	a.e.setReactionsTold(ctx, told.key, told.upTo)
	res, err := a.rt.Prompt(ctx, req)
	if err != nil {
		a.e.setReactionsTold(context.WithoutCancel(ctx), told.key, told.since)
	}
	// A runtime that cannot hand the model the note of a denial with the
	// tool result (ACP has no field for it) gets the note as a follow-up
	// in the same turn, so the bot acts on what the user wrote.
	_, inline := a.rt.(runtime.DenialNoter)
	for i := 0; i < maxDenialFollowUps && err == nil && res.StopReason == runtime.StopEndTurn && ctx.Err() == nil; i++ {
		notes := t.host.takeDenialNotes()
		if len(notes) == 0 || inline {
			break
		}
		res, err = a.rt.Prompt(ctx, runtime.PromptRequest{Content: []runtime.ContentBlock{{Type: "text", Text: denialFollowUp(notes)}}})
	}
	return res, err
}

// maxDenialFollowUps bounds the follow-up prompts of one turn.
const maxDenialFollowUps = 3

type denialNote struct {
	title, note string
	check       bool // the safety check said no, not the user
}

func denialFollowUp(notes []denialNote) string {
	var b strings.Builder
	b.WriteString("[System notice from Acorn about a request for approval.]\n\n")
	user := false
	for _, n := range notes {
		if n.check {
			fmt.Fprintf(&b, "About %q: %s\n", domain.Truncate(n.title, 200), n.note)
			continue
		}
		user = true
		fmt.Fprintf(&b, "The user denied %q and wrote: %q\n", domain.Truncate(n.title, 200), n.note)
	}
	if user {
		b.WriteString("\nDo what the user wrote now, in this turn. Do not run the denied action.")
	} else {
		b.WriteString("\nIf you have already told the user about this and nothing is left to do, answer with one short sentence.")
	}
	return b.String()
}

type brainError struct {
	err   error
	brain runtime.Brain
}

func (b *brainError) Error() string { return b.err.Error() }
func (b *brainError) Unwrap() error { return b.err }

func humanError(err error) string {
	var ue runtime.UserError
	if errors.As(err, &ue) && ue.UserMessage() != "" {
		return ue.UserMessage()
	}
	text := err.Error()
	var re *acp.RPCError
	if errors.As(err, &re) {
		text = re.Text() // without codes and raw data
	}
	var be *brainError
	if errors.As(err, &be) {
		if errors.Is(err, ErrNoRuntime) {
			return "No installed brain can run " + BrainLabel(be.brain) + "."
		}
		return "The brain " + BrainLabel(be.brain) + " could not start: " + text
	}
	return text
}

func (a *actor) writeSystem(ctx context.Context, bot domain.Bot, turnID, level, code, text string) {
	it := domain.Item{ThreadID: bot.ThreadID, Kind: domain.KindSystem, Author: threads.SystemAuthor(),
		Status: domain.ItemDone, Text: &text, Data: domain.MustJSON(domain.SystemData{Level: level, Code: domain.StrPtr(code)})}
	if turnID != "" {
		it.TurnID = &turnID
	}
	_ = a.e.Writer.Create(ctx, &it)
}

// --- turnHost: runtime events -> items ---

const flushEvery = 750 * time.Millisecond

type turnHost struct {
	a      *actor
	bot    domain.Bot
	turnID string
	ctx    context.Context // permission waits

	mu        sync.Mutex
	cur       *domain.Item // streaming assistant/thinking item
	curText   strings.Builder
	lastFlush time.Time
	lastText  string // text of the last assistant message
	tools     map[string]*toolCall
	toolOrder []string
	plan      *domain.Item
	usage     *domain.UsageTotal
	rusage    *runtime.Usage // all the runtime reported, for the usage records
	toolCalls int

	// Routine turns: filter removes the NOTHING_TO_REPORT sentinel from the
	// answer; held is answer text that does not say anything yet (no item is
	// made for it); quiet marks the answers so that they do not count as
	// unread until the run turns out to have a finding.
	filter   *sentinelFilter
	held     string
	quiet    bool
	kept     bool                  // a run Acorn keeps itself (kept.go): nobody is asked
	lastItem *domain.Item          // the last assistant message with text
	routine  *domain.AnswerRoutine // set for a run beside the chat

	compacting *domain.Item // the compaction that runs now

	writeFailed bool // logged already (wrote)

	denials []denialNote                   // notes of denials the model has not seen yet
	marked  map[string]bool                // outside sources noted in this turn (safety.go)
	refused map[string]bool                // tool calls that were not allowed: they read nothing
	steps   map[string]domain.ToolCallData // calls of subagents, which have no item (stopwork.go)
}

// toolCall is a call of a tool with its item in the thread.
type toolCall struct {
	item *domain.Item
	data domain.ToolCallData
}

// save writes the state of a call into its item. Call with h.mu held.
func (h *turnHost) save(c *toolCall) {
	c.item.Data = domain.MustJSON(c.data)
	h.wrote(h.a.e.Writer.Update(h.bg(), c.item))
}

// toolSucceeded reports whether a call of the tool completed in this turn.
func (h *turnHost) toolSucceeded(server, tool string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, c := range h.tools {
		if d := c.data; d.Status == "completed" && domain.Deref(d.Server) == server && domain.Deref(d.Tool) == tool {
			return true
		}
	}
	return false
}

func (h *turnHost) sentinelSeen() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.filter != nil && h.filter.seen
}

func (h *turnHost) takeDenialNotes() []denialNote {
	h.mu.Lock()
	defer h.mu.Unlock()
	n := h.denials
	h.denials = nil
	return n
}

// unquietLast makes the last answer of a quiet turn a normal message.
func (h *turnHost) unquietLast(ctx context.Context) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.lastItem == nil {
		return
	}
	h.lastItem.Data = h.answerData(false)
	h.wrote(h.a.e.Writer.Promote(context.WithoutCancel(ctx), h.lastItem))
}

// rewriteLast changes the text of the last answer.
func (h *turnHost) rewriteLast(ctx context.Context, text string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.lastItem == nil {
		return
	}
	h.lastText, h.lastItem.Text = text, &text
	h.wrote(h.a.e.Writer.Update(context.WithoutCancel(ctx), h.lastItem))
}

// wrote reports whether a write to the thread worked, and logs the first one of
// the turn that did not. Call with h.mu held.
func (h *turnHost) wrote(err error) bool {
	if err != nil && !h.writeFailed {
		h.writeFailed = true
		h.a.e.Log.Error("engine: the thread misses a part of a turn", "turn", h.turnID, "err", err)
	}
	return err == nil
}

func (h *turnHost) bg() context.Context { return context.WithoutCancel(h.ctx) }

// breakText ends the text item that streams now, so that what the bot
// writes next shows as a new item (below a message steered into the turn).
// then runs while no item can be written.
func (h *turnHost) breakText(then func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closeText(h.bg(), domain.ItemDone)
	if then != nil {
		then()
	}
}

// Emit implements runtime.Host.
func (h *turnHost) Emit(ev runtime.Event) {
	h.mu.Lock()
	defer h.mu.Unlock()
	ctx := h.bg()
	switch ev := ev.(type) {
	case runtime.TextDelta:
		h.text(ctx, ev)
	case runtime.ToolCall:
		h.closeText(ctx, domain.ItemDone)
		h.tool(ctx, ev)
	case runtime.SubagentCall:
		h.subagentCall(ctx, ev.Call)
	case runtime.Plan:
		h.setPlan(ctx, ev)
	case runtime.Usage:
		if ev.Source != "" {
			// Not part of the turn (a summary for a handoff).
			h.a.recordUsage(ctx, h.bot, "", nil, ev)
			return
		}
		if h.rusage == nil {
			h.rusage = &runtime.Usage{}
		}
		h.rusage.Add(ev)
		h.usage = &domain.UsageTotal{InputTokens: h.rusage.InputTokens, OutputTokens: h.rusage.OutputTokens}
	case runtime.Compaction:
		h.closeText(ctx, domain.ItemDone)
		h.compaction(ctx, ev)
	case runtime.Notice:
		h.closeText(ctx, domain.ItemDone)
		level := ev.Level
		if level == "" {
			level = "info"
		}
		it := domain.Item{ThreadID: h.bot.ThreadID, TurnID: &h.turnID, Kind: domain.KindSystem, Author: threads.SystemAuthor(),
			Status: domain.ItemDone, Text: domain.Ptr(ev.Text), Data: domain.MustJSON(domain.SystemData{Level: level})}
		h.wrote(h.a.e.Writer.Create(ctx, &it))
	}
}

func (h *turnHost) text(ctx context.Context, ev runtime.TextDelta) {
	if ev.Text == "" {
		return
	}
	kind := domain.KindAssistantMessage
	if ev.Channel == "thought" {
		kind = domain.KindThinking
	}
	if kind != domain.KindAssistantMessage {
		h.flushHeld(ctx) // may start an answer item, which is closed next
	}
	if h.cur != nil && h.cur.Kind != kind {
		h.closeText(ctx, domain.ItemDone)
	}
	h.write(ctx, kind, ev.Text)
}

// flushHeld ends a stretch of filtered answer text: what the filter held
// back is shown if it says something, and dropped otherwise.
func (h *turnHost) flushHeld(ctx context.Context) {
	if h.filter == nil {
		return
	}
	rest := h.filter.Flush()
	if h.cur != nil && h.cur.Kind == domain.KindAssistantMessage {
		if rest != "" {
			h.append(ctx, rest)
		}
		return
	}
	if text := h.held + rest; hasContent(text) {
		h.held = ""
		h.append(ctx, strings.TrimLeft(text, " \t\r\n"))
		return
	}
	h.held = ""
}

// write adds text of one kind to the thread. In a routine turn the answer
// goes through the sentinel filter first.
func (h *turnHost) write(ctx context.Context, kind domain.ItemKind, text string) {
	if kind == domain.KindAssistantMessage && h.filter != nil {
		text = h.filter.Write(text)
		if h.cur == nil {
			// No item yet: wait until the answer says something, so that a
			// bare sentinel (with quotes or a full stop) leaves no message.
			h.held += text
			if !hasContent(h.held) {
				return
			}
			text, h.held = strings.TrimLeft(h.held, " \t\r\n"), ""
		}
		if text == "" {
			return
		}
	}
	if h.cur == nil {
		author := threads.BotAuthor(h.bot)
		data := json.RawMessage(`{}`)
		if kind == domain.KindAssistantMessage {
			data = h.answerData(h.quiet)
		}
		it := &domain.Item{ThreadID: h.bot.ThreadID, TurnID: &h.turnID, Kind: kind, Author: author,
			Status: domain.ItemStreaming, Text: domain.Ptr(text), Data: data}
		if !h.wrote(h.a.e.Writer.Create(ctx, it)) {
			return
		}
		h.cur = it
		h.curText.Reset()
		h.curText.WriteString(text)
		h.lastFlush = time.Now()
		switch kind {
		case domain.KindThinking:
			h.a.setStateAsync(domain.StateThinking, "")
		case domain.KindAssistantMessage:
			h.a.setDoing(domain.DoingWriting)
		}
		return
	}
	h.append(ctx, text)
}

// append adds text to the streaming item (or starts an answer with it).
func (h *turnHost) append(ctx context.Context, text string) {
	if h.cur == nil {
		f := h.filter
		h.filter = nil // text is already filtered
		h.write(ctx, domain.KindAssistantMessage, text)
		h.filter = f
		return
	}
	h.curText.WriteString(text)
	h.a.e.Writer.Delta(h.cur, text)
	if time.Since(h.lastFlush) > flushEvery {
		h.cur.Text = domain.Ptr(h.curText.String())
		h.cur.UpdatedAt = domain.Now()
		h.wrote(h.a.e.Store.SaveItem(ctx, h.cur)) // no event: clients have the deltas
		h.lastFlush = time.Now()
	}
}

// closeText ends the streaming text item.
func (h *turnHost) closeText(ctx context.Context, status domain.ItemStatus) {
	h.flushHeld(ctx)
	if h.cur == nil {
		return
	}
	text := h.curText.String()
	if h.filter != nil && h.cur.Kind == domain.KindAssistantMessage {
		text = strings.TrimRight(text, " \t\r\n") // what stood before a removed sentinel
	}
	h.cur.Text = domain.Ptr(text)
	h.cur.Status = status
	if h.cur.Kind == domain.KindAssistantMessage && strings.TrimSpace(text) != "" {
		h.lastText = text
		h.lastItem = h.cur
	}
	h.wrote(h.a.e.Writer.Update(ctx, h.cur))
	h.cur = nil
	h.curText.Reset()
}

func toolItemStatus(s string) domain.ItemStatus {
	switch s {
	case "completed":
		return domain.ItemDone
	case "failed":
		return domain.ItemError
	}
	return domain.ItemStreaming
}

func normalizeToolKind(tc runtime.ToolCall) string {
	k := tc.Kind
	if tc.Server == "acorn" && (k == "" || k == "other" || k == "mcp") {
		if strings.HasPrefix(tc.Tool, "computer_") {
			return "computer"
		}
		return "acorn"
	}
	if k == "" {
		if tc.Server != "" {
			return "mcp"
		}
		return "other"
	}
	return k
}

// tool creates or updates a tool_call item (zero fields = unchanged).
func (h *turnHost) tool(ctx context.Context, tc runtime.ToolCall) {
	c, ok := h.tools[tc.ID]
	if !ok {
		c = &toolCall{data: domain.ToolCallData{ToolCallID: tc.ID, Status: "pending", Locations: []runtime.Location{}}}
	}
	d := &c.data
	if tc.Title != "" {
		d.Title = tc.Title
	}
	if tc.Kind != "" || !ok {
		d.Kind = normalizeToolKind(tc)
	}
	if tc.Status != "" {
		d.Status = tc.Status
	}
	if json.Valid(tc.Input) {
		d.Input = tc.Input
	}
	if tc.Output != "" {
		d.Output = domain.Ptr(tc.Output)
	}
	if tc.Server != "" {
		d.Server = domain.Ptr(tc.Server)
	}
	if tc.Tool != "" {
		d.Tool = domain.Ptr(tc.Tool)
	}
	if len(tc.Locations) > 0 {
		d.Locations = tc.Locations
	}
	if tc.Diff != nil {
		d.Diff = tc.Diff
	}
	if d.Title == "" {
		d.Title = domain.Deref(d.Tool)
	}
	h.timing(d, tc)
	h.markTool(*d, false)
	if !ok {
		c.item = &domain.Item{ThreadID: h.bot.ThreadID, TurnID: &h.turnID, Kind: domain.KindToolCall, Author: threads.BotAuthor(h.bot),
			Status: callItemStatus(*d), Text: domain.Ptr(d.Title), Data: domain.MustJSON(d)}
		if !h.wrote(h.a.e.Writer.Create(ctx, c.item)) {
			return
		}
		h.tools[tc.ID] = c
		h.toolOrder = append(h.toolOrder, tc.ID)
		h.toolCalls++
		if h.a.TaskID() != "" {
			h.a.e.taskStep(h.a.TaskID(), d.Title, true)
		}
		h.a.setStateAsync(domain.StateWorking, doingOf(d.Kind))
		return
	}
	if h.a.TaskID() != "" && tc.Title != "" {
		h.a.e.taskStep(h.a.TaskID(), d.Title, false)
	}
	open := c.item.Status == domain.ItemStreaming
	c.item.Status, c.item.Text = callItemStatus(*d), domain.Ptr(d.Title)
	if open && tc.Status == "failed" && h.ctx.Err() != nil {
		// The stop of the turn killed it: nobody knows how far it came
		// (see workDone.add).
		c.item.Status = domain.ItemCancelled
	}
	h.save(c)
}

func (h *turnHost) setPlan(ctx context.Context, p runtime.Plan) {
	entries := p.Entries
	if entries == nil {
		entries = []runtime.PlanEntry{}
	}
	data := domain.MustJSON(domain.PlanData{Entries: entries})
	if h.plan == nil {
		h.plan = &domain.Item{ThreadID: h.bot.ThreadID, TurnID: &h.turnID, Kind: domain.KindPlan, Author: threads.BotAuthor(h.bot),
			Status: domain.ItemStreaming, Data: data}
		if !h.wrote(h.a.e.Writer.Create(ctx, h.plan)) {
			h.plan = nil
		}
		return
	}
	h.plan.Data = data
	h.wrote(h.a.e.Writer.Update(ctx, h.plan))
}

// finish closes everything still streaming at the end of the turn.
func (h *turnHost) finish(cancelled bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	ctx := h.bg()
	status := domain.ItemDone
	if cancelled {
		status = domain.ItemCancelled
	}
	h.closeText(ctx, status)
	for _, id := range h.toolOrder {
		c := h.tools[id]
		if c.item.Status != domain.ItemStreaming {
			continue
		}
		h.markTool(c.data, true)
		c.item.Status = domain.ItemDone
		if cancelled {
			c.data.Status, c.item.Status = "failed", domain.ItemCancelled
		}
		closeWork(&c.data, cancelled)
		h.save(c)
	}
	for _, d := range h.steps {
		h.markTool(d, true)
	}
	if h.plan != nil {
		h.plan.Status = domain.ItemDone
		h.wrote(h.a.e.Writer.Update(ctx, h.plan))
	}
}

// writeSummary closes a turn in the thread. A turn the user stopped has the
// status cancelled, so that clients do not show it as finished.
func (h *turnHost) writeSummary(ctx context.Context, d time.Duration, status domain.ItemStatus) {
	h.mu.Lock()
	defer h.mu.Unlock()
	data := domain.TurnSummaryData{DurationMs: d.Milliseconds(), ToolCalls: h.toolCalls, Brain: h.bot.Brain, Usage: h.usage}
	it := domain.Item{ThreadID: h.bot.ThreadID, TurnID: &h.turnID, Kind: domain.KindTurnSummary, Author: threads.SystemAuthor(),
		Status: status, Data: domain.MustJSON(data)}
	h.wrote(h.a.e.Writer.Create(ctx, &it))
}

func (h *turnHost) turnUsage() *runtime.Usage {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.rusage == nil {
		return nil
	}
	u := *h.rusage
	return &u
}

// recordUsage stores token use of the bot's brain.
func (a *actor) recordUsage(ctx context.Context, bot domain.Bot, turnID string, r *domain.Routine, u runtime.Usage) {
	if u.SessionCostUSD > 0 && a.resumes() {
		_ = a.e.Store.SetSessionCost(context.WithoutCancel(ctx), bot.ID, a.storedAs(a.rtBrain), u.SessionCostUSD)
	}
	ev := usage.Event{At: a.e.cfg.Now(), BotID: bot.ID, BotName: bot.Name, TurnID: turnID, Brain: bot.Brain, Usage: u}
	if r != nil {
		ev.RoutineID, ev.RoutineName = r.ID, r.Name
	}
	a.e.Usage.Record(context.WithoutCancel(ctx), ev)
}

func (h *turnHost) lastAssistantText() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.lastText
}

// RequestPermission implements runtime.Host: the approvals engine decides.
func (h *turnHost) RequestPermission(ctx context.Context, req runtime.PermissionRequest) runtime.PermissionDecision {
	tc := req.ToolCall
	h.mu.Lock()
	if req.Subagent != "" {
		// A step of a subagent: it shows there, not as an item of its own.
		h.closeText(h.bg(), domain.ItemDone)
	} else if _, ok := h.tools[tc.ID]; !ok || tc.ID == "" {
		if tc.ID == "" {
			tc.ID = domain.NewID()
		}
		if tc.Status == "" {
			tc.Status = "pending"
		}
		h.closeText(h.bg(), domain.ItemDone)
		h.tool(h.bg(), tc)
	}
	var d domain.ToolCallData
	if c := h.tools[tc.ID]; c != nil {
		d = c.data
	} else if req.Subagent != "" {
		d = stepData(tc)
	}
	h.mu.Unlock()
	d.ToolCallID = tc.ID
	if domain.Deref(d.Server) == "" && tc.Server != "" {
		d.Server = domain.Ptr(tc.Server)
	}
	return h.permit(ctx, d, req.Options, false)
}

// permit decides about a tool call of this turn. told: the agent reads the
// note of a denial itself, so it needs no message about it.
func (h *turnHost) permit(ctx context.Context, d domain.ToolCallData, options []runtime.PermissionOption, told bool) (out runtime.PermissionDecision) {
	allowed := false
	defer func() {
		if !allowed {
			h.mu.Lock()
			if h.refused == nil {
				h.refused = map[string]bool{}
			}
			h.refused[d.ToolCallID] = true
			h.mu.Unlock()
		}
	}()

	// Acorn's own tools and the connection gateway check approvals
	// themselves; asking here too would ask the user twice.
	server := domain.Deref(d.Server)
	if server == "acorn" || h.a.e.isGatewayServer(h.bg(), h.bot, server) {
		allowed = true
		return pickOption(options, true)
	}
	// A run that Acorn keeps has only Acorn's tools; nobody is there to ask.
	if h.kept {
		return pickOption(options, false)
	}
	// Bot permissions come before rules. They are read anew: what the user turns
	// off during a turn is off for the rest of it.
	bot, err := h.a.e.Store.Bot(h.bg(), h.bot.ID)
	if err != nil {
		h.a.e.Log.Error("engine: read what a bot may do", "bot", h.bot.ID, "err", err)
		return h.refuse(pickOption(options, false), firstOf(d.Title, "the action"), "Acorn could not read what you may do, so it did not allow this. Try again.", told, true)
	}
	may := bot.Permissions
	if (d.Kind == "execute" && !may.Shell) || (d.Kind == "fetch" && !may.Network) {
		out = pickOption(options, false)
		out.Note, out.FromAcorn = "This is turned off for you in your settings, so nobody was asked. Go on without it. If the task needs it, tell the user; only they can turn it on.", true
		return out
	}
	merged, cancel := mergeCtx(ctx, h.ctx)
	defer cancel()
	areq := approvals.Request{
		BotID: h.bot.ID, ThreadID: h.bot.ThreadID, TurnID: h.turnID,
		Kind: d.Kind, Server: server, Tool: domain.Deref(d.Tool), Title: d.Title,
		Input: d.Input, Preview: d.Subject(), Reason: approvals.ReasonFrom(d.Input),
	}
	if areq.Kind == "" {
		areq.Kind = "other"
	}
	if areq.Kind == "execute" && approvals.OnlyReads(areq.Preview) {
		areq.ReadOnly = domain.Ptr(true)
	}
	asked := h.a.e.cfg.Now()
	dec, forbidden := approvals.Decision{}, false
	if d.Kind == "fetch" {
		if dec, forbidden = h.a.e.Approvals.Forbidden(merged, areq); !forbidden {
			if why := h.siteStop(merged, may, d, areq.Reason); why != "" {
				if merged.Err() != nil {
					return runtime.PermissionDecision{Cancelled: true}
				}
				return h.refuse(pickOption(options, false), firstOf(d.Title, "the page"), why, told, true)
			}
		}
	}
	if !forbidden {
		dec = h.a.e.checkAction(merged, h.bot, h.a.Session, d, areq)
	}
	if dec.Allowed && h.a.e.cfg.Now().Sub(asked) > time.Second {
		h.restart(d.ToolCallID) // the time it waited for an answer is not run time
	}
	if !dec.Allowed && (dec.Outcome == approvals.OutcomeCancelled || merged.Err() != nil) {
		return runtime.PermissionDecision{Cancelled: true}
	}
	allowed = dec.Allowed
	// The agent always gets a one-time answer, also after "Always allow".
	// An agent that is told "always" stops asking for the rest of its
	// session, for every action of that kind, and the rule the user sees in
	// the app would no longer be what decides.
	out = pickOption(options, dec.Allowed)
	if text := dec.DenialText(); text != "" {
		return h.refuse(out, firstOf(d.Title, areq.Preview, "the action"), text, told, true)
	}
	if note := strings.TrimSpace(dec.Answer); !dec.Allowed && note != "" && dec.RequestID != "" {
		// The user wrote something with the denial: the model must see it.
		if told {
			note = "The user denied this and wrote: " + note
		}
		return h.refuse(out, firstOf(d.Title, areq.Preview, "the action"), note, told, false)
	}
	return out
}

// refuse gives a denial its note. told: the agent reads it by itself. check:
// the words are Acorn's and not the user's.
func (h *turnHost) refuse(out runtime.PermissionDecision, title, note string, told, check bool) runtime.PermissionDecision {
	out.Note, out.FromAcorn = note, check
	if !told {
		h.mu.Lock()
		h.denials = append(h.denials, denialNote{title: title, note: note, check: check})
		h.mu.Unlock()
	}
	return out
}

// checkAction asks the approvals about an action of a session. What the files
// hold that a command starts is part of the question, because the command runs
// them at once. While the check or the user thinks, another call of the bot can
// write into one of them, so a yes counts only for files that are still the same.
func (e *Engine) checkAction(ctx context.Context, bot domain.Bot, session domain.Session, d domain.ToolCallData, req approvals.Request) approvals.Decision {
	bg := context.WithoutCancel(ctx)
	starts := d.Kind == "execute" && !approvals.OnlyReads(req.Preview)
	readFiles := func() (changed bool) {
		files := e.evidence.FilesOf(bg, bot, d)
		for _, src := range files.Sources() {
			src.BotID, src.TurnID = bot.ID, req.TurnID
			e.Approvals.MarkSession(bg, session, src)
		}
		before := req.ScriptsKey
		req.Scripts, req.ScriptsKey, req.ScriptsCut = "", "", false
		if starts {
			whole := false
			req.Scripts, req.ScriptsKey, whole = files.Shown(req.Preview)
			req.ScriptsCut = !whole
		}
		return req.ScriptsKey != before
	}
	readFiles()
	for range 3 {
		dec := e.Approvals.Check(ctx, req)
		if !dec.Allowed || !starts || !readFiles() {
			return dec
		}
	}
	return approvals.Decision{Outcome: approvals.OutcomeReview, Answer: "The files that the command starts change all the time."}
}

func firstOf(vs ...string) string {
	for _, v := range vs {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// pickOption maps an allow/deny decision to one of the runtime's options.
func pickOption(opts []runtime.PermissionOption, allow bool) runtime.PermissionDecision {
	want := []string{"reject_once", "reject_always"}
	if allow {
		want = []string{"allow_once", "allow_always"}
	}
	for _, k := range want {
		for _, o := range opts {
			if o.Kind == k {
				return runtime.PermissionDecision{OptionID: o.ID}
			}
		}
	}
	if !allow {
		return runtime.PermissionDecision{Cancelled: true}
	}
	if len(opts) > 0 {
		return runtime.PermissionDecision{OptionID: opts[0].ID}
	}
	return runtime.PermissionDecision{}
}

// mergeCtx is cancelled when either context ends.
func mergeCtx(a, b context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(a)
	stop := context.AfterFunc(b, cancel)
	return ctx, func() { stop(); cancel() }
}

// setStateAsync changes the state without blocking the caller on events.
func (a *actor) setStateAsync(state domain.BotState, doing string) {
	a.mu.Lock()
	changed := a.state != state || a.doing != doing
	a.state, a.doing = state, doing
	a.mu.Unlock()
	if changed {
		a.publishStatus()
	}
}

// setDoing changes what a busy bot does and leaves its state alone.
func (a *actor) setDoing(doing string) {
	a.mu.Lock()
	changed := a.doing != doing
	a.doing = doing
	a.mu.Unlock()
	if changed {
		a.publishStatus()
	}
}

// doingOf is the picture for a tool call of that kind.
func doingOf(kind string) string {
	switch kind {
	case "read", "search", "fetch":
		return domain.DoingReading
	case "edit", "delete", "move":
		return domain.DoingWriting
	case "execute", "computer":
		return domain.DoingComputer
	}
	return ""
}
