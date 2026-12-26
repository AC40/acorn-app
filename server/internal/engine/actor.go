package engine

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"sync"
	"time"

	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/features"
	"acorn/internal/runtime"
)

// input is one entry of a bot's queue.
type input struct {
	kind domain.TurnTrigger
	message

	// steering: the brain is being asked to take this message into the
	// running turn; it stays first in the queue and is not started.
	steering bool
	// steered: the prompt content is for a running turn (another header).
	steered bool
	// hold: the message is for the running turn or right after it (steer,
	// send now); no other session of the chat answers it (front.go).
	hold bool
	// front: the prompt content is for a front session.
	front bool

	// voice calls (voicecall.go): callTask marks work the voice half handed
	// over, turnID is the id its turn gets, callLines is what was said in
	// calls since the brain's last turn.
	callTask  bool
	turnID    string
	runTurn   string // the turn it runs in now
	callLines string

	// bot messages
	fromBotID     string
	expectsReply  bool
	replyToItemID string // the sender's out item, for the reply's replyToItemId
	hops          int
	replied       bool // bot_reply was used, no automatic reply

	// routines
	routine      *domain.Routine
	runID        string
	runTrigger   domain.TriggerType
	senders      []string // who wrote the mails that started it
	scheduledFor time.Time
	kept         string // what Acorn knows for a run that it keeps itself (kept.go)

	// group turns: why it is this bot's turn, who passed the message on,
	// how many members the lead may still name
	groupID       string
	groupReason   string
	groupBy       string
	groupHandoffs int
	groupFresh    bool

	// background tasks (tasks.go): the turns of a task, and the turn in
	// which the owner reads the results of a batch
	taskPrompt   string // the job, for a session that does not know it
	taskFrom     string // the bot that wrote to a running task ("" = the user)
	taskFollowUp bool   // not the first turn of the task
	taskFresh    bool   // the session does not hold the earlier turns
	batchID      string
	origin       domain.TaskOrigin
	results      []domain.Task
	told         []domain.Task // tasks the prompt speaks of besides (taskNotes)

	// again: the input takes up earlier work (work.go). gap: the session of
	// the bot's own brain missed what came after this item (fallback.go).
	again *continuation
	// apart: what other sessions of the chat were asked when the server
	// stopped; not part of this input (front.go).
	apart []string
	gap   int64
	// stopped: the user stopped it before its turn began (actor.mu).
	stopped bool
	// done receives the outcome when the turn ends (or never runs).
	done chan turnOutcome
}

// turnOutcome is what came of an input, for whoever waits on it (group rounds).
type turnOutcome struct {
	end   turnEnd
	final string // the answer
	err   error  // of a turn that failed
}

// finish hands the outcome to a waiter, once.
func (in *input) finish(out turnOutcome) {
	if in.done == nil {
		return
	}
	select {
	case in.done <- out:
	default:
	}
}

// inputFromItem rebuilds a queued input after a restart.
func inputFromItem(it domain.Item) (*input, bool) {
	switch it.Kind {
	case domain.KindUserMessage:
		return &input{kind: domain.TurnByUser, message: userMessage(it)}, true
	case domain.KindBotMessage:
		var d domain.BotMessageData
		_ = json.Unmarshal(it.Data, &d)
		if d.Direction != "in" {
			return nil, false
		}
		return &input{kind: domain.TurnByBot, message: message{itemID: it.ID, seq: it.Seq, text: domain.Deref(it.Text)},
			fromBotID: d.FromBotID, expectsReply: d.ExpectsReply, replyToItemID: domain.Deref(d.PeerItemID)}, true
	}
	return nil, false
}

type switchReq struct {
	from, to runtime.Brain
}

// turnState is the running turn, shared with Cancel and tools.
type turnState struct {
	id        string
	in        *input
	started   time.Time
	rt        runtime.Runtime
	host      *turnHost
	permStop  context.CancelFunc // ends permission waits right away
	stop      context.CancelFunc // ends the Prompt context (after a grace)
	cancelled bool
	over      chan struct{} // closed at the end of the turn
	// noHandoff: the turn was a slash command sent without the handoff the
	// session still needs; the next turn carries it.
	noHandoff bool
	// fallbackNote says why no fallback brain took over, for the error.
	fallbackNote string
}

type actor struct {
	e *Engine
	domain.Session
	ctx  context.Context
	quit context.CancelFunc
	wake chan struct{}
	done chan struct{}

	mu    sync.Mutex
	queue []*input
	// drained: the actor has stopped, nothing takes from the queue any more.
	drained bool
	// heldEnd is the end of a task's turn that waits: a message was being
	// given to the brain (input.steering) when the turn ended. If the brain
	// took it, the task has ended; if not, the message is the next turn.
	heldEnd   *turnOutcome
	turn      *turnState
	sw        *switchReq
	controls  []func() // run between turns (session.go)
	live      bool     // a runtime is open
	state     domain.BotState
	detail    *string
	doing     string          // what the avatar shows (domain.Doing…)
	approvals map[string]bool // open requests; true: a question
	lastPub   domain.BotStatus
	freeTimer *time.Timer

	freeMu sync.Mutex // keepFree

	// Owned by the actor goroutine.
	rt       runtime.Runtime
	rtBrain  runtime.Brain
	rtHolds  bool     // the live session already holds the thread
	rtKey    string   // sessionKey the live session was opened with
	seenSeq  int64    // front sessions: how far this one knows the chat,
	ownTurns []string // and the turns it did itself
	standIn  *standIn // the fallback of a session that is not kept (fallback.go)
}

func newActor(e *Engine, s domain.Session, parent context.Context) *actor {
	ctx, cancel := context.WithCancel(parent)
	return &actor{e: e, Session: s, ctx: ctx, quit: cancel, wake: make(chan struct{}, 1),
		done: make(chan struct{}), state: domain.StateIdle, approvals: map[string]bool{}}
}

func (a *actor) isChat() bool  { return a.Kind == domain.SessionChat }
func (a *actor) isFront() bool { return a.Kind == domain.SessionFront }

// resumes: the agent's own session is kept, and opened again after a restart.
// A routine run and a side session start fresh each time.
func (a *actor) resumes() bool {
	return a.Kind == domain.SessionChat || a.Kind == domain.SessionGroup || a.Kind == domain.SessionTask
}

// storedAs is the name under which the agent's session with this brain is
// stored: those of groups and tasks apart from the chat's.
func (a *actor) storedAs(b domain.Brain) string {
	return domain.HarnessKey(b) + a.Suffix()
}

func (a *actor) poke() {
	select {
	case a.wake <- struct{}{}:
	default:
	}
}

func (a *actor) enqueue(in *input) {
	a.mu.Lock()
	if a.drained {
		a.mu.Unlock()
		in.finish(turnOutcome{})
		return
	}
	a.queue = append(a.queue, in)
	a.mu.Unlock()
	a.publishStatus()
	a.poke()
	if a.isChat() || a.isFront() {
		go a.keepFree()
	}
}

func (a *actor) removeQueued(itemID string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	for i, in := range a.queue {
		if in.itemID == itemID && !in.steering {
			a.queue = append(a.queue[:i], a.queue[i+1:]...)
			return true
		}
	}
	return false
}

// removeQueuedRun takes a waiting routine run out of the queue.
func (a *actor) removeQueuedRun(runID string) *input {
	a.mu.Lock()
	defer a.mu.Unlock()
	for i, in := range a.queue {
		if in.runID == runID {
			a.queue = append(a.queue[:i], a.queue[i+1:]...)
			return in
		}
	}
	return nil
}

func (a *actor) requestSwitch(from, to runtime.Brain) {
	a.mu.Lock()
	if a.sw != nil {
		a.sw.to = to
	} else {
		a.sw = &switchReq{from: from, to: to}
	}
	a.mu.Unlock()
	a.poke()
}

func (a *actor) stop() {
	a.cancelTurn()
	a.quit()
	<-a.done
}

func (a *actor) currentTurnID() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.turn == nil {
		return ""
	}
	return a.turn.id
}

// currentInput returns the input of the running turn (nil when idle).
func (a *actor) currentInput() *input {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.turn == nil {
		return nil
	}
	return a.turn.in
}

// cancelTurn stops the turn that runs. It is false when there is none, or when
// it was stopped before.
func (a *actor) cancelTurn() bool {
	return a.cancelTurnIf(func(*turnState) bool { return true })
}

// cancelTurnIf stops the running turn when it is the one that is meant. The
// next turn cannot take its place in between: match runs with a.mu held.
func (a *actor) cancelTurnIf(match func(*turnState) bool) bool {
	a.mu.Lock()
	t := a.turn
	if t == nil || !match(t) || t.cancelled {
		a.mu.Unlock()
		return false
	}
	t.cancelled = true
	defer a.publishStatus() // canSteer is false now
	// t.rt is set once the brain has started; while it is still starting
	// there is nothing to cancel yet (prompt sees t.cancelled and stops).
	rt := t.rt
	a.mu.Unlock()
	t.permStop()
	go a.e.Approvals.CancelTurn(context.Background(), a.BotID, t.id)
	if rt != nil {
		go a.cancelBrain(t, rt)
	}
	time.AfterFunc(a.e.cfg.CancelGrace, t.stop)
	return true
}

// cancelInput stops an input and the turn that runs now. An input whose turn
// has not begun comes next and ends without reaching the brain; it is not just
// taken out, because the end of a turn also settles its item and its tasks.
func (a *actor) cancelInput(in *input) {
	a.mu.Lock()
	in.stopped = true
	if i := slices.Index(a.queue, in); i > 0 {
		a.queue = slices.Insert(slices.Delete(a.queue, i, i+1), 0, in)
	}
	a.mu.Unlock()
	a.cancelTurn()
}

// cancelBrain tells the brain to stop. A brain that has not taken the prompt
// yet has nothing to cancel and forgets it, so it hears it again while the
// turn goes on; without this such a turn runs until the grace time is over.
func (a *actor) cancelBrain(t *turnState, rt runtime.Runtime) {
	for _, wait := range []time.Duration{0, 200 * time.Millisecond, time.Second, 2 * time.Second} {
		select {
		case <-t.over:
		case <-time.After(wait):
		}
		a.mu.Lock()
		same := a.turn == t
		a.mu.Unlock()
		if !same {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = rt.Cancel(ctx)
		cancel()
	}
}

// --- status ---

func (a *actor) status() domain.BotStatus {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.statusLocked()
}

func (a *actor) statusLocked() domain.BotStatus {
	st := domain.BotStatus{State: a.state, Detail: a.detail, Doing: a.doing, QueueLength: len(a.queue), Queue: a.queueIDsLocked(), CanSteer: a.canSteerLocked()}
	if a.turn != nil {
		st.CurrentTurnID = domain.Ptr(a.turn.id)
		st.Free = a.isChat() && a.e.cfg.FreeAfter >= 0 && time.Since(a.turn.started) >= a.e.cfg.FreeAfter
		if len(a.approvals) > 0 {
			st.State = domain.StateWaitingApproval
			st.Detail = domain.Ptr("Waiting for your answer")
			for _, question := range a.approvals {
				if !question {
					st.Detail = domain.Ptr("Waiting for your approval")
				}
			}
		}
	}
	return st
}

func (a *actor) setState(state domain.BotState, detail *string) {
	a.mu.Lock()
	a.state, a.detail, a.doing = state, detail, ""
	a.mu.Unlock()
	a.publishStatus()
}

func (a *actor) approvalChanged(id string, pending, question bool) {
	a.mu.Lock()
	if pending {
		a.approvals[id] = question
	} else {
		delete(a.approvals, id)
	}
	a.mu.Unlock()
	a.publishStatus()
}

// publishStatus sends bot.status when it changed (group.status for a
// bot's session in a group).
func (a *actor) publishStatus() {
	switch a.Kind {
	case domain.SessionGroup:
		a.e.publishGroupStatus(a.GroupID())
		return
	case domain.SessionTask:
		a.e.taskChanged(a.TaskID())
		return
	case domain.SessionRoutine, domain.SessionFront:
		a.publishBeside()
		return
	case domain.SessionSide:
		a.sideChanged()
		return
	}
	beside := a.e.besideRuns(a.BotID)
	st := a.e.withFronts(a.BotID, a.status())
	a.mu.Lock()
	st.Beside = beside
	same := reflect.DeepEqual(st, a.lastPub)
	if !same {
		a.lastPub = st
	}
	a.mu.Unlock()
	if !same {
		a.e.Bus.Publish(events.TypeBotStatus, map[string]any{"botId": a.BotID, "status": st})
	}
}

// --- loop ---

func (a *actor) run() {
	defer close(a.done)
	defer a.closeRuntime()
	defer a.drain()
	idle := time.NewTimer(time.Hour)
	idle.Stop()
	for {
		a.mu.Lock()
		if a.ctx.Err() != nil {
			a.mu.Unlock()
			return // what still waits is drained
		}
		sw := a.sw
		a.sw = nil
		var in *input
		var ended *turnOutcome
		var control func()
		switch {
		case sw != nil:
		case len(a.controls) > 0:
			control, a.controls = a.controls[0], a.controls[1:]
		case len(a.queue) == 0:
			ended, a.heldEnd = a.heldEnd, nil
		case !a.queue[0].steering && a.takeSlot():
			in = a.queue[0]
			a.queue = a.queue[1:]
			a.heldEnd = nil
		}
		a.mu.Unlock()

		switch {
		case sw != nil:
			a.doSwitch(sw)
			continue
		case control != nil:
			control()
			continue
		case in != nil:
			idle.Stop()
			a.runTurn(in)
			a.afterBeside()
			continue
		case ended != nil:
			a.e.taskTurnEnded(a, *ended)
		}
		if a.rt != nil {
			after := idleTimeout
			if a.isFront() {
				after = min(after, frontIdle)
			}
			idle.Reset(after)
		}
		select {
		case <-a.ctx.Done():
			return
		case <-a.wake:
		case <-idle.C:
			a.closeRuntime()
		}
	}
}

// drain tells waiters of inputs that will never run that they ended.
func (a *actor) drain() {
	a.mu.Lock()
	q := a.queue
	a.queue, a.drained = nil, true
	a.mu.Unlock()
	for _, in := range q {
		in.finish(turnOutcome{})
	}
}

// --- runtime lifecycle ---

// sessionHost is the Host given to a runtime for its whole life. It routes
// events to the running turn; outside a turn they are dropped. The agent's
// command list is kept for the bot at any time.
type sessionHost struct {
	a       *actor
	harness string
}

func (h sessionHost) current() *turnHost {
	h.a.mu.Lock()
	defer h.a.mu.Unlock()
	if h.a.turn == nil {
		return nil
	}
	return h.a.turn.host
}

func (h sessionHost) Emit(ev runtime.Event) {
	if c, ok := ev.(runtime.Commands); ok {
		h.a.e.setCommands(h.a.BotID, h.harness, c.List)
		return
	}
	if c, ok := ev.(runtime.Context); ok {
		h.a.onContext(c)
		return
	}
	if u, ok := ev.(runtime.Usage); ok && u.Source != "" {
		// A summary for a handoff, asked between turns.
		h.a.mu.Lock()
		brain := h.a.rtBrain
		h.a.mu.Unlock()
		if bot, err := h.a.e.Store.Bot(h.a.ctx, h.a.BotID); err == nil {
			bot.Brain = brain
			h.a.recordUsage(h.a.ctx, bot, "", nil, u)
		}
		return
	}
	if t := h.current(); t != nil {
		t.Emit(ev)
		return
	}
	if c, ok := ev.(runtime.SubagentCall); ok {
		if d := stepData(c.Call); d.Ended() { // a subagent that went on after the turn
			h.a.markOutside(d, "", nil)
		}
	}
}

func (h sessionHost) RequestPermission(ctx context.Context, req runtime.PermissionRequest) runtime.PermissionDecision {
	if t := h.current(); t != nil {
		return t.RequestPermission(ctx, req)
	}
	return runtime.PermissionDecision{Cancelled: true}
}

// idleTimeout closes a runtime that had no turn for this long.
const idleTimeout = 15 * time.Minute

func (a *actor) closeRuntime() {
	if a.rt == nil {
		return
	}
	if err := a.rt.Close(); err != nil {
		a.e.Log.Warn("engine: close runtime", "bot", a.BotID, "err", err)
	}
	a.rt = nil
	a.rtHolds = false
	a.setLive(false)
}

func (a *actor) setLive(on bool) {
	a.mu.Lock()
	a.live = on
	a.mu.Unlock()
}

// ensureRuntime makes sure a live runtime runs bot.Brain.
func (a *actor) ensureRuntime(ctx context.Context, bot domain.Bot) error {
	key := a.e.sessionKey(ctx, bot, a.GroupID())
	if a.rt != nil && a.rtKey != key {
		// Abilities, instructions or connections changed: the brain only learns its
		// tools and prompt when the session opens, so reopen it (it resumes below).
		a.closeRuntime()
	}
	if a.rt != nil {
		if brainEqual(a.rtBrain, bot.Brain) {
			return nil
		}
		if a.rtBrain.SameHarness(bot.Brain) && keepsSettings(a.rtBrain, bot.Brain) {
			if err := a.rt.SetModel(ctx, bot.Brain.Model, bot.Brain.Options); err == nil {
				if a.rtBrain.Model != bot.Brain.Model && a.isChat() {
					a.e.windowUnknown(ctx, bot.ID)
				}
				a.rtBrain = bot.Brain
				return nil
			}
		}
		a.closeRuntime()
	}
	f := a.e.factoryFor(bot.Brain)
	if f == nil {
		return ErrNoRuntime
	}
	rt, err := f.New(bot.Brain)
	if err != nil {
		return err
	}
	resumeID, cost := "", 0.0
	if a.resumes() {
		if rs, err := a.e.Store.RuntimeSession(ctx, bot.ID, a.storedAs(bot.Brain)); err == nil {
			resumeID, cost = rs.SessionID, rs.CostUSD
		}
	}
	cfg, err := a.e.sessionConfig(ctx, bot, a.Session, resumeID)
	if err != nil {
		return err
	}
	cfg.CostSoFar = cost
	switch a.Kind {
	case domain.SessionChat:
		if features.On(a.ctx, a.e.Store, features.Tasks) {
			cfg.SystemPrompt += chatPrompt
		}
	case domain.SessionTask:
		if err := a.e.taskSession(ctx, &cfg, bot, a.TaskID()); err != nil {
			return err
		}
	case domain.SessionRoutine:
		cfg.SystemPrompt += besidePrompt
		if err := a.e.keptConfig(ctx, &cfg, bot, a.RoutineID()); err != nil {
			return err
		}
	case domain.SessionSide:
		cfg.SystemPrompt += sidePrompt
	case domain.SessionFront:
		cfg.SystemPrompt += frontPrompt(features.On(a.ctx, a.e.Store, features.Tasks))
	}
	host := sessionHost{a: a, harness: domain.HarnessKey(bot.Brain)}
	sid, resumed, err := rt.Open(ctx, cfg, host)
	if err != nil && resumeID != "" {
		// The old session is gone: start fresh.
		cfg.ResumeID = ""
		sid, resumed, err = rt.Open(ctx, cfg, host)
	}
	if err != nil {
		_ = rt.Close()
		return err
	}
	a.seenSeq, a.ownTurns = 0, nil
	a.rt, a.rtBrain, a.rtHolds, a.rtKey = rt, bot.Brain, resumed, key
	a.setLive(true)
	if !resumed {
		cost = 0
	}
	if !resumed && a.isChat() {
		a.e.setContext(ctx, bot.ID, nil) // a new session: its size is not known yet
	}
	if sid != "" && a.resumes() {
		_ = a.e.Store.PutRuntimeSession(ctx, domain.RuntimeSession{BotID: bot.ID, Harness: a.storedAs(bot.Brain), Brain: bot.Brain,
			SessionID: sid, CostUSD: cost, UpdatedAt: domain.Now()})
	}
	return nil
}
