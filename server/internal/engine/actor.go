package engine

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"time"

	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/runtime"
	"acorn/internal/store"
	"acorn/internal/tools"
)

// Turn triggers.
const (
	triggerUser    = "user"
	triggerBot     = "bot"
	triggerRoutine = "routine"
	triggerSystem  = "system"
	triggerGroup   = "group" // a member's turn in a group chat
)

// input is one entry of a bot's queue.
type input struct {
	kind   string
	itemID string // the item that shows the input in the thread ("" for system)
	seq    int64
	text   string

	attachments []domain.AttachmentRef
	voice       bool
	mentions    []domain.Mention
	replyTo     *domain.ReplyRef
	quotes      []domain.Quote
	// steering: the brain is being asked to take this message into the
	// running turn; it stays first in the queue and is not started.
	steering bool
	// steered: the prompt content is for a running turn (another header).
	steered bool
	// hold: the message is for the running turn or right after it (steer,
	// send now); no other session of the chat answers it (front.go).
	hold bool
	// front: the prompt content is for a front session.
	front  bool
	source *domain.MessageSource // a Telegram chat or an email
	// prepared: Acorn wrote the text when the user pressed a button; others
	// names whose words it can hold (domain.UserMessageData).
	prepared bool
	others   string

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
	eventFrom    string // label of what started the run: "Email from anna@x.example"
	runTrigger   string // schedule | webhook | watch | event | manual
	scheduledFor time.Time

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

	// again: the input takes up earlier work (work.go). gap: the session of
	// the bot's own brain missed what came after this item (fallback.go).
	again *continuation
	// apart: what other sessions of the chat were asked when the server
	// stopped; not part of this input (front.go).
	apart []string
	gap   int64
	// done receives the outcome when the turn ends (or never runs).
	done chan turnOutcome
}

// turnOutcome is how a turn ended, for whoever waits on it (group rounds).
type turnOutcome struct {
	final     string
	err       error
	cancelled bool
	ran       bool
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
func inputFromItem(ctx context.Context, s *store.Store, it domain.Item) (*input, bool) {
	in := &input{itemID: it.ID, seq: it.Seq, text: domain.Deref(it.Text)}
	switch it.Kind {
	case domain.KindUserMessage:
		var d domain.UserMessageData
		_ = json.Unmarshal(it.Data, &d)
		in.kind, in.attachments, in.voice, in.mentions, in.replyTo, in.source = triggerUser, d.Attachments, d.Voice, d.Mentions, d.ReplyTo, d.Source
		in.quotes = d.Quotes
		in.prepared, in.others = d.Prepared, d.Others
		return in, true
	case domain.KindBotMessage:
		var d domain.BotMessageData
		_ = json.Unmarshal(it.Data, &d)
		if d.Direction != "in" {
			return nil, false
		}
		in.kind, in.fromBotID, in.expectsReply = triggerBot, d.FromBotID, d.ExpectsReply
		in.replyToItemID = domain.Deref(d.PeerItemID)
		return in, true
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
	// noHandoff: the turn was a slash command sent without the handoff the
	// session still needs; the next turn carries it.
	noHandoff bool
	// fallbackNote says why no fallback brain took over, for the error.
	fallbackNote string
}

type actor struct {
	e       *Engine
	key     string // botID, botID@groupID (its session in a group), botID@routine:<id> (a run beside the chat) or botID#taskID (a background task)
	botID   string
	groupID string
	beside  string // the routine this session runs beside the chat ("" = none)
	taskID  string // set for the session of a background task
	side    string // the side chat of this session ("" = none)
	ctx     context.Context
	quit    context.CancelFunc
	wake    chan struct{}
	done    chan struct{}

	mu    sync.Mutex
	queue []*input
	// heldEnd is the end of a task's turn that waits: a message was being
	// given to the brain (input.steering) when the turn ended. If the brain
	// took it, the task has ended; if not, the message is the next turn.
	heldEnd   *turnOutcome
	turn      *turnState
	sw        *switchReq
	controls  []func() // run between turns (session.go)
	live      bool     // a runtime is open
	state     string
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

func newActor(e *Engine, key string, parent context.Context) *actor {
	ctx, cancel := context.WithCancel(parent)
	rest, taskID, _ := strings.Cut(key, "#")
	botID, groupID, beside := splitKeys(rest)
	_, side, _ := strings.Cut(rest, "@"+tools.SideSession)
	return &actor{e: e, key: key, side: side, botID: botID, groupID: groupID, beside: beside, taskID: taskID, ctx: ctx, quit: cancel, wake: make(chan struct{}, 1),
		done: make(chan struct{}), state: domain.StateIdle, approvals: map[string]bool{}}
}

func (a *actor) poke() {
	select {
	case a.wake <- struct{}{}:
	default:
	}
}

func (a *actor) enqueue(in *input) {
	a.mu.Lock()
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

func (a *actor) cancelTurn() bool {
	a.mu.Lock()
	t := a.turn
	if t == nil || t.cancelled {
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
	if a.e.Approvals != nil {
		go a.e.Approvals.CancelTurn(context.Background(), a.botID, t.id)
	}
	if rt != nil {
		go a.cancelBrain(t, rt)
	}
	time.AfterFunc(a.e.cfg.CancelGrace, t.stop)
	return true
}

// cancelBrain tells the brain to stop. A brain that has not taken the prompt
// yet has nothing to cancel and forgets it, so it hears it again while the
// turn goes on; without this such a turn runs until the grace time is over.
func (a *actor) cancelBrain(t *turnState, rt runtime.Runtime) {
	for _, wait := range []time.Duration{0, 200 * time.Millisecond, time.Second, 2 * time.Second} {
		time.Sleep(wait)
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
		st.Free = a.e != nil && a.isChat() && a.e.cfg.FreeAfter >= 0 && time.Since(a.turn.started) >= a.e.cfg.FreeAfter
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

func (a *actor) setState(state string, detail *string) {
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
	if a.groupID != "" {
		a.e.publishGroupStatus(a.groupID)
		return
	}
	if a.beside != "" {
		a.publishBeside()
		return
	}
	if a.taskID != "" {
		a.e.taskChanged(a.taskID)
		return
	}
	if a.isFront() {
		a.publishBeside()
		return
	}
	if a.side != "" {
		a.sideChanged()
		return
	}
	beside := a.e.besideRuns(a.botID)
	st := a.e.withFronts(a.botID, a.status())
	a.mu.Lock()
	st.Beside = beside
	same := st.State == a.lastPub.State && st.Doing == a.lastPub.Doing && st.QueueLength == a.lastPub.QueueLength &&
		domain.Deref(st.Detail) == domain.Deref(a.lastPub.Detail) &&
		domain.Deref(st.CurrentTurnID) == domain.Deref(a.lastPub.CurrentTurnID) &&
		slices.Equal(st.Queue, a.lastPub.Queue) && st.CanSteer == a.lastPub.CanSteer && st.Free == a.lastPub.Free &&
		slices.Equal(st.Beside, a.lastPub.Beside) &&
		slices.EqualFunc(st.Answers, a.lastPub.Answers, func(x, y domain.AnswerNow) bool {
			return x.TurnID == y.TurnID && x.State == y.State && x.Doing == y.Doing && domain.Deref(x.Detail) == domain.Deref(y.Detail)
		})
	if !same {
		a.lastPub = st
	}
	a.mu.Unlock()
	if !same {
		a.e.Bus.Publish(events.TypeBotStatus, map[string]any{"botId": a.botID, "status": st})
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

		if a.ctx.Err() != nil {
			return
		}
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
			after := a.e.cfg.IdleTimeout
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
	a.queue = nil
	a.mu.Unlock()
	for _, in := range q {
		in.finish(turnOutcome{cancelled: true})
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
		h.a.e.setCommands(h.a.botID, h.harness, c.List)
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
		if bot, err := h.a.e.Store.Bot(h.a.ctx, h.a.botID); err == nil {
			bot.Brain = brain
			h.a.recordUsage(h.a.ctx, bot, "", nil, u)
		}
		return
	}
	if t := h.current(); t != nil {
		t.Emit(ev)
		return
	}
	if c, ok := ev.(runtime.SubagentCall); ok && ended(c.Call.Status) {
		// A subagent that went on after the turn.
		h.a.markOutside(stepData(c.Call), "", nil)
	}
}

func (h sessionHost) RequestPermission(ctx context.Context, req runtime.PermissionRequest) runtime.PermissionDecision {
	if t := h.current(); t != nil {
		return t.RequestPermission(ctx, req)
	}
	return runtime.PermissionDecision{Cancelled: true}
}

func (a *actor) closeRuntime() {
	if a.rt == nil {
		return
	}
	if err := a.rt.Close(); err != nil {
		a.e.Log.Warn("engine: close runtime", "bot", a.botID, "err", err)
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
	key := a.e.sessionKey(ctx, bot, a.groupID)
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
	harness := domain.HarnessKey(bot.Brain)
	stored := harness + groupSuffix(a.groupID) + taskSuffix(a.taskID) // group and task sessions are stored apart
	resumeID, cost := "", 0.0
	if rs, err := a.e.Store.RuntimeSession(ctx, bot.ID, stored); err == nil && a.beside == "" && a.side == "" {
		resumeID, cost = rs.SessionID, rs.CostUSD
	}
	cfg, err := a.e.sessionConfig(ctx, bot, resumeID, a.groupID)
	if err != nil {
		return err
	}
	cfg.CostSoFar = cost
	a.e.besideConfig(&cfg, a.beside)
	a.e.keptConfig(ctx, &cfg, bot, a.beside)
	a.e.sideConfig(&cfg, a.side)
	a.e.chatConfig(&cfg, a)
	if a.taskID != "" {
		a.e.taskSession(ctx, &cfg, bot, a.taskID)
	}
	if err := a.e.ownToken(ctx, &cfg, bot.ID, a.key); err != nil {
		return err
	}
	host := sessionHost{a: a, harness: harness}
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
	if sid != "" && a.beside == "" && a.side == "" { // a run beside the chat starts fresh each time
		_ = a.e.Store.PutRuntimeSession(ctx, domain.RuntimeSession{BotID: bot.ID, Harness: stored, Brain: bot.Brain,
			SessionID: sid, CostUSD: cost, UpdatedAt: domain.Now()})
	}
	return nil
}
