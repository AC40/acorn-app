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

// runTurn runs one input to completion.
func (a *actor) runTurn(in *input) {
	e := a.e
	ctx := a.ctx
	var outcome turnOutcome
	defer func() { in.finish(outcome) }()
	bot, err := e.Store.Bot(ctx, a.botID)
	if err != nil {
		return // bot deleted
	}
	if a.groupID != "" {
		// A session in a group writes into the group's thread.
		g, err := e.Store.Group(ctx, a.groupID)
		if err != nil || !isMember(g, bot.ID) {
			return // group deleted or bot no longer in it
		}
		bot.ThreadID = g.ThreadID
	}
	if a.side != "" && !a.isFront() {
		s, err := e.Store.Side(ctx, a.side)
		if err != nil {
			return // closed
		}
		bot.ThreadID = s.ThreadID
	}
	if !a.takeUp(ctx, in) {
		e.endUnstartedRun(in)
		return // it was taken back
	}
	bot.Brain = a.brainFor(bot, in)
	if a.taskID != "" {
		if bot, err = e.taskBot(ctx, bot, a.taskID); err != nil {
			return // task deleted
		}
	}
	if in.kind == triggerTaskResults {
		if in.again != nil && len(in.results) > 0 {
			// tried again: the same results, also when they count as read
		} else if in.results = e.collectResults(ctx, bot, in); len(in.results) == 0 && !e.openWork(ctx, in, "") {
			e.dropWake(ctx, in)
			return // an earlier turn read them already
		}
	}
	outcome.ran = true
	start := e.cfg.Now()
	turnID := in.turnID
	if turnID == "" {
		turnID = domain.NewID()
	}
	in.runTurn = turnID
	_ = e.Store.CreateTurn(ctx, domain.Turn{ID: turnID, ThreadID: bot.ThreadID, BotID: bot.ID, Trigger: in.kind,
		Status: "running", Brain: bot.Brain, InputItemID: in.itemID, StartedAt: start})
	if a.isFront() {
		e.noteFront(ctx, bot.ID, turnID)
	}
	if in.itemID != "" {
		// In a group several turns answer one message; the first one starts it.
		if it, err := e.Store.Item(ctx, in.itemID); err == nil && it.Status == domain.ItemQueued {
			it.Status, it.TurnID = domain.ItemDone, &turnID
			if in.kind == triggerTaskResults && len(in.results) > 0 {
				d := resultsData(in.batchID, in.origin, in.routine, in.results)
				it.Data, it.Text = domain.MustJSON(d), domain.Ptr(resultsLine(d))
			}
			if in.kind == triggerUser || in.kind == triggerTaskResults {
				// A message that waited shows where its turn starts.
				if moved, _ := e.Store.MoveItemToEnd(ctx, &it); moved {
					in.seq = it.Seq // the handoff takes everything before it
				}
			}
			_ = e.Writer.Update(ctx, &it)
		}
	}

	a.chooseBrain(ctx, &bot, turnID, in)
	promptCtx, stop := context.WithCancel(ctx)
	defer stop()
	permCtx, permStop := context.WithCancel(promptCtx)
	defer permStop()
	host := &turnHost{a: a, bot: bot, turnID: turnID, ctx: permCtx, tools: map[string]*domain.Item{}}
	kept := false // a run whose last words nobody reads
	if in.runID != "" {
		// A routine may answer with the sentinel; it must never reach the user.
		host.filter = &sentinelFilter{}
		host.kept = e.isKept(in.routine)
		kept = host.kept && in.routine.Notify == domain.NotifyNever
		host.quiet = kept || in.routine != nil && in.routine.Notify == domain.NotifyOnFindings
		if a.beside != "" && in.routine != nil {
			host.routine = &domain.AnswerRoutine{ID: in.routine.ID, Name: in.routine.Name}
		}
	}
	t := &turnState{id: turnID, in: in, started: time.Now(), host: host, permStop: permStop, stop: stop}

	a.mu.Lock()
	a.turn = t
	a.state, a.detail, a.doing = domain.StateThinking, nil, ""
	a.mu.Unlock()
	a.publishStatus()
	e.Bus.Publish(events.TypeTurnStarted, map[string]any{"threadId": bot.ThreadID, "botId": bot.ID, "turnId": turnID, "trigger": in.kind,
		"inputItemId": in.itemID, "forUser": !in.origin.Owes()})
	a.sayTakeUp(ctx, bot, turnID, in)
	go a.keepFree() // messages can wait behind it already
	if a.isChat() && e.cfg.FreeAfter > 0 {
		defer time.AfterFunc(e.cfg.FreeAfter, a.publishStatus).Stop() // BotStatus.Free
	}

	a.markInput(ctx, bot, in, turnID)
	res, runErr := a.promptOrFallback(promptCtx, &bot, in, t)

	a.mu.Lock()
	byHand := t.cancelled
	cancelled := byHand || res.StopReason == runtime.StopCancelled
	a.mu.Unlock()
	if errors.Is(runErr, context.Canceled) && (cancelled || ctx.Err() != nil) {
		runErr = nil
		cancelled = true
	}
	// cut: the stop of the server ended it. It stays a running turn in the
	// store, so that the next start goes on with it (restart.go).
	cut := ctx.Err() != nil && !byHand && (cancelled || runErr != nil)
	endCtx := ctx
	if cut {
		runErr, cancelled = nil, true
	} else {
		endCtx = context.WithoutCancel(ctx) // it did end; a stop now changes nothing
	}
	host.finish(cancelled)
	if a.isFront() && e.Approvals != nil {
		// The chat goes on with what was said here.
		e.Approvals.PassMarks(endCtx, a.key, bot.ID, bot.ID)
	}
	if u := host.turnUsage(); u != nil {
		// Also for failed turns: the calls before the failure were paid for.
		a.recordUsage(ctx, bot, turnID, in.routine, *u)
	}

	status := "completed"
	switch {
	case runErr != nil:
		status = "error"
		a.turnFailed(endCtx, bot, t, in, runErr)
		a.closeRuntime() // it may be broken; the next turn starts fresh
	case cut:
		status = "cancelled"
	case cancelled:
		status = "cancelled"
		a.writeSystem(endCtx, bot, turnID, "info", "cancelled", "Stopped.")
	default:
		if !t.noHandoff {
			a.rtHolds = true
		}
		if res.StopReason == runtime.StopMaxTokens || res.StopReason == runtime.StopMaxTurnRequests || res.StopReason == runtime.StopRefusal {
			a.writeSystem(ctx, bot, turnID, "warning", res.StopReason, stopReasonText(res.StopReason))
		}
	}
	if runErr == nil && !cut {
		host.writeSummary(ctx, e.cfg.Now().Sub(start), cancelled)
	}
	errText := ""
	if runErr != nil {
		errText = runErr.Error()
	}
	if !cut {
		_ = e.Store.FinishTurn(endCtx, turnID, status, errText, e.cfg.Now())
		if in.again != nil {
			_ = e.Store.DeleteSetting(endCtx, againPrefix+turnID)
		}
	}

	final := strings.TrimSpace(res.FinalText)
	if final == "" {
		final = strings.TrimSpace(host.lastAssistantText())
	}
	if host.sentinelSeen() && !strings.Contains(final, routines.NothingToReport) {
		final = routines.NothingToReport
	}
	if host.quiet && !kept && runErr == nil && !cancelled && final != "" && !strings.Contains(final, routines.NothingToReport) {
		// The run found something: its answer now counts as a new message.
		host.unquietLast(ctx)
	}

	if a.taskID != "" {
		// The result is the last message, without remarks made on the way.
		final = cmp.Or(strings.TrimSpace(host.lastAssistantText()), final)
	}
	outcome.final, outcome.err, outcome.cancelled = final, runErr, cancelled

	// Results count as read before the bot shows as idle. A turn that a
	// server stop cut off has not read them; one that ended in time has.
	if in.kind == triggerTaskResults && (status == "completed" || ctx.Err() == nil && (runErr == nil || in.origin.Owes())) {
		e.markDelivered(context.WithoutCancel(ctx), in.results)
	}

	a.mu.Lock()
	a.turn = nil
	a.doing = ""
	if runErr != nil {
		a.state, a.detail = domain.StateError, domain.Ptr(humanError(runErr))
	} else {
		a.state, a.detail = domain.StateIdle, nil
	}
	a.mu.Unlock()
	a.publishStatus()
	e.Bus.Publish(events.TypeTurnCompleted, map[string]any{"threadId": bot.ThreadID, "botId": bot.ID, "turnId": turnID,
		"trigger": in.kind, "status": status, "inputItemId": in.itemID})
	if a.isChat() || a.isFront() {
		if a.isChat() {
			e.flushContext(ctx, bot.ID)
		}
		if b, err := e.Store.Bot(ctx, bot.ID); err == nil {
			e.Decorate(&b)
			e.Bus.Publish(events.TypeBotUpdated, b)
		}
	}

	if a.taskID != "" {
		e.taskTurnEnded(a, outcome)
		return
	}
	if runErr == nil && !cancelled && e.openWork(ctx, in, turnID) {
		return // background tasks still work on it: the turn with their results answers
	}
	if a.beside != "" && runErr == nil && !cancelled {
		final = e.noteBeside(ctx, bot, in, host, final)
	}
	if e.cfg.Kept != nil && a.isChat() && in.kind == triggerUser && runErr == nil && !cancelled && final != "" {
		e.cfg.Kept.Answered(ctx, bot.ID, final)
	}

	// Follow-ups: routine bookkeeping and bot replies.
	if in.runID != "" && e.Routines != nil {
		var itemID *string
		if in.itemID != "" {
			itemID = &in.itemID
		}
		res := routines.RunResult{OK: runErr == nil && !cancelled, Cancelled: cancelled && runErr == nil, FinalText: final,
			ItemID: itemID, Notified: host.toolSucceeded("acorn", "notify_user"), Told: host.toldUser()}
		if runErr != nil {
			res.Reason = humanError(runErr)
		}
		e.Routines.FinishRun(ctx, in.runID, res)
	}
	a.mu.Lock()
	replied := in.replied
	a.mu.Unlock()
	if in.expectsReply && !replied && in.fromBotID != "" {
		switch {
		case runErr != nil:
			a.e.deliverReply(ctx, bot, in.fromBotID, "(I could not answer: "+humanError(runErr)+")", in.replyToItemID, in.itemID, in.hops+1)
		case cancelled:
			a.e.deliverReply(ctx, bot, in.fromBotID, "(My turn was stopped before I could answer.)", in.replyToItemID, in.itemID, in.hops+1)
		case final != "":
			a.e.deliverReply(ctx, bot, in.fromBotID, final, in.replyToItemID, in.itemID, in.hops+1)
		}
	}
}

func stopReasonText(r string) string {
	switch r {
	case runtime.StopMaxTokens:
		return "The answer was cut off because it reached the length limit."
	case runtime.StopMaxTurnRequests:
		return "The turn stopped because it reached the step limit."
	case runtime.StopRefusal:
		return "The brain refused to continue."
	}
	return r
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
	if in.kind == triggerGroup {
		in.groupFresh = !a.rtHolds // a new session gets the longer stretch of the group
	}
	in.taskFresh = !a.rtHolds
	if a.isChat() && !isSlashCommand(bot, in) {
		a.e.readCall(ctx, bot, in, a.rtHolds)
	}
	in.front = a.isFront()
	req := runtime.PromptRequest{Content: a.addBesideNews(ctx, bot, in, a.addKeptNews(ctx, bot, in, a.e.promptContent(ctx, bot, in)))}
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
	case a.side != "":
		req.Handoff = a.e.sideHandoff(ctx, bot, a.side, upTo)
	case a.beside != "":
		// A run beside the chat starts from its prompt alone.
	case a.groupID != "":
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
	res, err := a.rt.Prompt(ctx, req)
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
	tools     map[string]*domain.Item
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

	denials []denialNote                   // notes of denials the model has not seen yet
	marked  map[string]bool                // outside sources noted in this turn (safety.go)
	refused map[string]bool                // tool calls that were not allowed: they read nothing
	steps   map[string]domain.ToolCallData // calls of subagents, which have no item (stopwork.go)
}

// toolSucceeded reports whether a call of the tool completed in this turn.
func (h *turnHost) toolSucceeded(server, tool string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, it := range h.tools {
		var d domain.ToolCallData
		if json.Unmarshal(it.Data, &d) == nil && d.Status == "completed" && domain.Deref(d.Server) == server && domain.Deref(d.Tool) == tool {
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
	_ = h.a.e.Writer.Promote(context.WithoutCancel(ctx), h.lastItem)
}

// rewriteLast changes the text of the last answer.
func (h *turnHost) rewriteLast(ctx context.Context, text string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.lastItem == nil {
		return
	}
	h.lastText, h.lastItem.Text = text, &text
	_ = h.a.e.Writer.Update(context.WithoutCancel(ctx), h.lastItem)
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
		_ = h.a.e.Writer.Create(ctx, &it)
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
func (h *turnHost) write(ctx context.Context, kind, text string) {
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
		if err := h.a.e.Writer.Create(ctx, it); err != nil {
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
		_ = h.a.e.Store.UpdateItem(ctx, *h.cur) // no event: clients have the deltas
		h.lastFlush = time.Now()
	}
}

// closeText ends the streaming text item.
func (h *turnHost) closeText(ctx context.Context, status string) {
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
	_ = h.a.e.Writer.Update(ctx, h.cur)
	h.cur = nil
	h.curText.Reset()
}

func toolItemStatus(s string) string {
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
func (h *turnHost) tool(ctx context.Context, tc runtime.ToolCall) *domain.Item {
	it, ok := h.tools[tc.ID]
	var d domain.ToolCallData
	if ok {
		_ = json.Unmarshal(it.Data, &d)
	} else {
		d = domain.ToolCallData{ToolCallID: tc.ID, Status: "pending", Locations: []runtime.Location{}}
	}
	if tc.Title != "" {
		d.Title = tc.Title
	}
	if tc.Kind != "" || !ok {
		d.Kind = normalizeToolKind(tc)
	}
	if tc.Status != "" {
		d.Status = tc.Status
	}
	if len(tc.Input) > 0 {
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
	h.timing(&d, tc)
	h.markTool(d, false)
	data := domain.MustJSON(d)
	if !ok {
		it = &domain.Item{ThreadID: h.bot.ThreadID, TurnID: &h.turnID, Kind: domain.KindToolCall, Author: threads.BotAuthor(h.bot),
			Status: callItemStatus(d), Text: domain.Ptr(d.Title), Data: data}
		if err := h.a.e.Writer.Create(ctx, it); err != nil {
			return nil
		}
		h.tools[tc.ID] = it
		h.toolOrder = append(h.toolOrder, tc.ID)
		h.toolCalls++
		if h.a.taskID != "" {
			h.a.e.taskStep(h.a.taskID, d.Title, true)
		}
		h.a.setStateAsync(domain.StateWorking, doingOf(d.Kind))
		return it
	}
	if h.a.taskID != "" && tc.Title != "" {
		h.a.e.taskStep(h.a.taskID, d.Title, false)
	}
	open := it.Status == domain.ItemStreaming
	it.Data, it.Status, it.Text = data, callItemStatus(d), domain.Ptr(d.Title)
	if open && tc.Status == "failed" && h.ctx.Err() != nil {
		// The stop of the turn killed it: nobody knows how far it came
		// (see workDone.add).
		it.Status = domain.ItemCancelled
	}
	_ = h.a.e.Writer.Update(ctx, it)
	return it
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
		if err := h.a.e.Writer.Create(ctx, h.plan); err != nil {
			h.plan = nil
		}
		return
	}
	h.plan.Data = data
	_ = h.a.e.Writer.Update(ctx, h.plan)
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
		it := h.tools[id]
		if it.Status != domain.ItemStreaming {
			continue
		}
		var d domain.ToolCallData
		_ = json.Unmarshal(it.Data, &d)
		h.markTool(d, true)
		if cancelled {
			d.Status = "failed"
			it.Status = domain.ItemCancelled
		} else {
			it.Status = domain.ItemDone
		}
		closeWork(&d, cancelled)
		it.Data = domain.MustJSON(d)
		_ = h.a.e.Writer.Update(ctx, it)
	}
	for _, d := range h.steps {
		h.markTool(d, true)
	}
	if h.plan != nil {
		h.plan.Status = domain.ItemDone
		_ = h.a.e.Writer.Update(ctx, h.plan)
	}
}

// writeSummary closes a turn in the thread. A turn the user stopped has the
// status cancelled, so that clients do not show it as finished.
func (h *turnHost) writeSummary(ctx context.Context, d time.Duration, cancelled bool) {
	h.mu.Lock()
	data := domain.TurnSummaryData{DurationMs: d.Milliseconds(), ToolCalls: h.toolCalls, Brain: h.bot.Brain, Usage: h.usage}
	h.mu.Unlock()
	it := domain.Item{ThreadID: h.bot.ThreadID, TurnID: &h.turnID, Kind: domain.KindTurnSummary, Author: threads.SystemAuthor(),
		Status: domain.ItemDone, Data: domain.MustJSON(data)}
	if cancelled {
		it.Status = domain.ItemCancelled
	}
	_ = h.a.e.Writer.Create(context.WithoutCancel(ctx), &it)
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
	if u.SessionCostUSD > 0 && a.beside == "" && a.side == "" {
		_ = a.e.Store.SetSessionCost(context.WithoutCancel(ctx), bot.ID, domain.HarnessKey(a.rtBrain)+groupSuffix(a.groupID)+taskSuffix(a.taskID), u.SessionCostUSD)
	}
	if a.e.Usage == nil {
		return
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
	if it := h.tools[tc.ID]; it != nil {
		_ = json.Unmarshal(it.Data, &d)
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
		return pickOption(options, true, false)
	}
	// A run that Acorn keeps has only Acorn's tools; nobody is there to ask.
	if h.kept {
		return pickOption(options, false, false)
	}
	// Bot permissions come before rules.
	if (d.Kind == "execute" && !h.bot.Permissions.Shell) || (d.Kind == "fetch" && !h.bot.Permissions.Network) {
		return pickOption(options, false, false)
	}
	areq := approvals.Request{
		BotID: h.bot.ID, ThreadID: h.bot.ThreadID, TurnID: h.turnID,
		Kind: d.Kind, Server: server, Tool: domain.Deref(d.Tool), Title: d.Title,
		Input: d.Input, Preview: previewOf(d), Reason: approvals.ReasonFrom(d.Input),
	}
	if areq.Kind == "" {
		areq.Kind = "other"
	}
	if areq.Kind == "execute" && approvals.OnlyReads(areq.Preview) {
		areq.ReadOnly = domain.Ptr(true)
	}
	// Before the check and not after the call: a script runs at once.
	readFiles := func() {
		files := h.a.e.changedFiles(h.bg(), h.bot, d)
		for _, src := range keptIn(files) {
			src.BotID, src.TurnID = h.bot.ID, h.turnID
			h.a.e.Approvals.MarkSession(h.bg(), h.a.key, src)
		}
		areq.Scripts, areq.ScriptsKey, areq.ScriptsCut = "", "", false
		if len(files.all())+len(files.old)+len(files.hidden) > 0 && d.Kind == "execute" && !approvals.OnlyReads(areq.Preview) {
			whole := false
			areq.Scripts, areq.ScriptsKey, whole = scriptsIn(areq.Preview, files)
			areq.ScriptsCut = !whole
		}
	}
	readFiles()
	merged, cancel := mergeCtx(ctx, h.ctx)
	defer cancel()
	asked := h.a.e.cfg.Now()
	dec := h.a.e.Approvals.Check(merged, areq)
	// While the check or the user thinks, another call of the bot can write
	// into the file that this one starts.
	for tries := 0; dec.Allowed && d.Kind == "execute" && !approvals.OnlyReads(areq.Preview); tries++ {
		seen := areq.ScriptsKey
		if readFiles(); areq.ScriptsKey == seen {
			break
		}
		if tries == 2 {
			dec = approvals.Decision{Outcome: approvals.OutcomeReview, Answer: "The files that the command starts change all the time."}
			break
		}
		dec = h.a.e.Approvals.Check(merged, areq)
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
	out = pickOption(options, dec.Allowed, false)
	if text := dec.DenialText(); text != "" {
		out.Note = text
		if told {
			return out
		}
		h.mu.Lock()
		h.denials = append(h.denials, denialNote{title: firstOf(d.Title, areq.Preview, "the action"), note: text, check: true})
		h.mu.Unlock()
		return out
	}
	if note := strings.TrimSpace(dec.Answer); !dec.Allowed && note != "" && dec.RequestID != "" {
		// The user wrote something with the denial: the model must see it.
		out.Note = note
		if told {
			out.Note = "The user denied this and wrote: " + note
			return out
		}
		h.mu.Lock()
		h.denials = append(h.denials, denialNote{title: firstOf(d.Title, areq.Preview, "the action"), note: note})
		h.mu.Unlock()
	}
	return out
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
func pickOption(opts []runtime.PermissionOption, allow, always bool) runtime.PermissionDecision {
	want := []string{"reject_once", "reject_always"}
	if always {
		want = []string{"reject_always", "reject_once"}
	}
	if allow {
		want = []string{"allow_once", "allow_always"}
		if always {
			want = []string{"allow_always", "allow_once"}
		}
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

// previewOf finds the command, URL or path in tool input for rule matching.
func previewOf(d domain.ToolCallData) string {
	var m map[string]any
	if len(d.Input) > 0 && json.Unmarshal(d.Input, &m) == nil {
		for _, k := range []string{"command", "cmd", "url", "path", "file_path", "filePath", "target"} {
			switch v := m[k].(type) {
			case string:
				if v != "" {
					return v
				}
			case []any:
				parts := make([]string, 0, len(v))
				for _, p := range v {
					if s, ok := p.(string); ok {
						parts = append(parts, s)
					}
				}
				if len(parts) > 0 {
					return strings.Join(parts, " ")
				}
			}
		}
	}
	var paths []string // one edit can change several files
	for _, l := range d.Locations {
		if !slices.Contains(paths, l.Path) {
			paths = append(paths, l.Path)
		}
	}
	return strings.Join(paths, "\n")
}

// mergeCtx is cancelled when either context ends.
func mergeCtx(a, b context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(a)
	stop := context.AfterFunc(b, cancel)
	return ctx, func() { stop(); cancel() }
}

// setStateAsync changes the state without blocking the caller on events.
func (a *actor) setStateAsync(state, doing string) {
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
