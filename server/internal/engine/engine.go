// Package engine runs bots. Each bot has one actor goroutine with an input
// queue (user messages, bot messages, routine runs, system inputs). The
// actor runs one turn at a time on a runtime (the bot's brain), maps runtime
// events to thread items, sends permission requests to the approvals
// engine, and performs handoffs when the brain changes.
package engine

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"acorn/internal/approvals"
	"acorn/internal/approvals/evidence"
	"acorn/internal/auth"
	"acorn/internal/deps"
	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/files"
	"acorn/internal/memory"
	"acorn/internal/notify"
	"acorn/internal/routines"
	"acorn/internal/runtime"
	"acorn/internal/skills"
	"acorn/internal/store"
	"acorn/internal/threads"
	"acorn/internal/usage"
)

// RoutineSink is told when a routine run starts and ends (routines.Service).
type RoutineSink interface {
	SetRunItem(ctx context.Context, runID, itemID string)
	// FinishRun ends a run (see routines.RunResult).
	FinishRun(ctx context.Context, runID string, res routines.RunResult)
	// RetryRun runs a routine again for a run that failed. prepare gets the id
	// of the new run before it starts.
	RetryRun(ctx context.Context, runID string, prepare func(newRunID string)) (domain.RoutineRun, error)
}

// Deps are the services the engine uses. Log has a default.
type Deps struct {
	Store     *store.Store
	Bus       events.Publisher
	Writer    *threads.Writer
	Approvals *approvals.Service
	Memory    *memory.Service
	Files     *files.Manager
	Tokens    *auth.BotTokens
	Routines  RoutineSink
	Skills    *skills.Library
	Usage     UsageRecorder
	Notify    *notify.Service
	// Sites keeps bots to the websites the user chose (sites.go).
	Sites SiteGate
	// Spending knows the user's spending limits (spending.go).
	Spending Spending
	// LimitNote tells a bot what its programs may take ("" = nothing to say).
	LimitNote func(ctx context.Context, botID string) string
	Log       *slog.Logger
}

// UsageRecorder stores the token use of turns and summaries (usage.Service).
type UsageRecorder interface {
	Record(ctx context.Context, ev usage.Event)
}

// Config tunes the engine.
type Config struct {
	// Factories make the brains. Earlier ones win.
	Factories []runtime.Factory
	// BaseURL is how agent processes reach this server (MCP endpoints).
	BaseURL string
	// CancelGrace is how long a cancelled turn may take to stop before its
	// context is cancelled.
	CancelGrace time.Duration
	// TasksRunning is how many background tasks work at the same time.
	TasksRunning int
	// FreeAfter is how long a turn in a chat may take before another session
	// of the bot answers the user (front.go). Below 0: never.
	FreeAfter time.Duration
	// Now returns the current time (tests).
	Now func() time.Time
	// BinDir is a folder put first on every bot's PATH (holds the acorn
	// helper CLI). Optional.
	BinDir string
	// Sandbox returns the wrap function for a bot whose folder is botDir
	// (nil = no sandbox). Optional.
	Sandbox func(botDir string) runtime.WrapFunc
	// Extensions add to the tool guide of a bot (see Extension). Optional.
	Extensions []Extension
	// Kept is the feature that keeps routines of its own. Optional.
	Kept Kept
	// ResumeDelay is how long after a limit starts again its work goes on;
	// ResumeStart how long after the start of the server waiting work does.
	ResumeDelay, ResumeStart time.Duration
	// LimitReset asks when the used-up limit of a brain starts again (nil =
	// not known). Optional; the brain's own answer comes first.
	LimitReset func(ctx context.Context, b runtime.Brain) *time.Time
	// BrainReady says whether the user has set a brain up (the agent is
	// installed and signed in, the provider has a key). Optional.
	BrainReady func(ctx context.Context, b runtime.Brain) bool
	// BrainVersion names the installed version of an agent. When it changes,
	// a live session is opened again before its next turn. Optional.
	BrainVersion func(b runtime.Brain) string
	// SourceName names an agent ("acp") or provider ("api") the engine does
	// not know by itself. Optional.
	SourceName func(ctx context.Context, kind runtime.BrainKind, id string) string
	// ReviewDir is the empty folder the safety check runs in.
	ReviewDir string
	// SmallBrain picks a small, fast model of the same agent or provider
	// for the safety check and for suggestions. nil = the brain itself.
	SmallBrain func(ctx context.Context, b runtime.Brain) runtime.Brain
}

func (c *Config) defaults() {
	if c.ResumeDelay <= 0 {
		c.ResumeDelay = time.Minute
	}
	if c.ResumeStart <= 0 {
		c.ResumeStart = 5 * time.Second
	}
	if c.CancelGrace <= 0 {
		c.CancelGrace = 10 * time.Second
	}
	if c.TasksRunning <= 0 {
		c.TasksRunning = 8
	}
	if c.FreeAfter == 0 {
		c.FreeAfter = 20 * time.Second
	}
	if c.Now == nil {
		// In milliseconds, as the database keeps it: an event made from memory must
		// not look newer than the next one read from there.
		c.Now = domain.Now
	}
	c.BaseURL = strings.TrimRight(c.BaseURL, "/")
}

// Engine owns the bot actors.
type Engine struct {
	Deps
	cfg      Config
	evidence *evidence.Finder

	mu      sync.Mutex
	actors  map[domain.Session]*actor
	groups  map[string]*groupRunner
	ctx     context.Context
	cancel  context.CancelFunc
	wg      sync.WaitGroup
	pairs   pairGuard
	suggest suggester
	// restored are the routine runs Start put back into the queues; written
	// only there.
	restored map[string]bool
	besideMu sync.Mutex
	besideN  int // turns running beside chats
	newsMu   sync.Mutex
	tasks    taskBoard
	siteAsks siteAsks

	// Work that goes on after an error or a restart (recovery.go).
	resumeMu   sync.Mutex
	resuming   map[string]*input // by error item: waits for its turn
	resumeWake chan struct{}
	runsAgain  sync.Map // routine run id -> *continuation
	wakesAgain sync.Map // batch id -> *continuation
	lostRuns   sync.Map // ids of routine runs: lost, and the card says so
	contexts   contextStore
	sideMu     sync.Mutex // side chats: opened, written to, moved and closed one at a time
	askMu      sync.Mutex // AskAgain
	reviews    reviewPool
	newTools   sync.Map // names of agent tools Acorn does not know, once in the log
}

// Errors.
var (
	ErrNoRuntime = errors.New("no installed brain can run this bot")
	ErrNotQueued = errors.New("the message is not waiting in the queue")
	ErrHopLimit  = errors.New("too many messages passed between bots in a row")
	ErrStopped   = errors.New("the server is stopping")
	ErrSelf      = errors.New("a bot cannot message itself")
)

// New returns an engine and puts it into ref. Call Start before use.
func New(ref *Ref, d Deps, cfg Config) *Engine {
	cfg.defaults()
	deps.Check("engine", d, "Log")
	if d.Log == nil {
		d.Log = slog.Default()
	}
	e := &Engine{Deps: d, cfg: cfg, evidence: evidence.New(d.Store, d.Files, d.Approvals, cfg.Now),
		actors: map[domain.Session]*actor{}, groups: map[string]*groupRunner{},
		siteAsks: siteAsks{open: map[siteKey]*siteAsk{}, refused: dayMarks{}, told: dayMarks{}},
		resuming: map[string]*input{}, resumeWake: make(chan struct{}, 1),
		contexts: contextStore{m: map[string]*domain.BotContext{}, sent: map[string]time.Time{}, late: map[string]bool{}}}
	e.ctx, e.cancel = context.WithCancel(context.Background())
	e.suggest.one = make(chan struct{}, 1)
	e.reviews.slots = make(chan struct{}, reviewers)
	ref.Engine = e
	return e
}

func (e *Engine) factoryFor(b runtime.Brain) runtime.Factory {
	for _, f := range e.cfg.Factories {
		if f.Supports(b) {
			return f
		}
	}
	return nil
}

// CanRun reports whether a factory supports the brain.
func (e *Engine) CanRun(b runtime.Brain) bool { return e.factoryFor(b) != nil }

// Start recovers state left by a previous run and starts accepting inputs.
func (e *Engine) Start(ctx context.Context) error {
	e.restored = map[string]bool{}
	now := e.cfg.Now()
	s := e.Store
	cut := e.cutTurns(ctx)
	if err := s.InterruptRunningTurns(ctx, now); err != nil {
		return err
	}
	if err := s.FinishStreamingItems(ctx, now); err != nil {
		return err
	}
	if stale, err := s.ExpireStaleApprovals(ctx, now); err != nil {
		e.Log.Error("engine: end approvals of the last run", "err", err)
	} else {
		for _, r := range stale {
			if r.ItemID == "" {
				continue
			}
			if it, err := s.Item(ctx, r.ItemID); err == nil {
				it.Status, it.Data = domain.ItemCancelled, domain.MustJSON(r)
				_ = e.Writer.Update(ctx, &it)
			}
		}
	}
	e.goOnAfterRestart(ctx, cut) // before what waited behind these turns
	e.restoreRounds(ctx)
	if err := e.restoreQueues(ctx); err != nil {
		return err
	}
	if err := e.restoreTasks(ctx); err != nil {
		return err
	}
	e.spawn(func() { e.resumeLoop(e.ctx) })
	return nil
}

// restoreQueues re-enqueues messages that were waiting when the server
// stopped, also routine runs that had not begun: what started them (a mail,
// a webhook, the time of day) does not come again.
func (e *Engine) restoreQueues(ctx context.Context) error {
	byBot := map[string][]*input{}
	var bots []string
	for _, kind := range []domain.ItemKind{domain.KindUserMessage, domain.KindBotMessage, domain.KindRoutineRun} {
		items, err := e.Store.ItemsWithStatus(ctx, kind, domain.ItemQueued)
		if err != nil {
			return err
		}
		for _, it := range items {
			p, err := e.placeOf(ctx, it.ThreadID)
			if err != nil && !errors.Is(err, store.ErrNotFound) {
				return err
			}
			if p.group != nil && kind == domain.KindUserMessage {
				e.groupRunnerFor(p.group.ID).enqueue(&groupMsg{message: userMessage(it)})
			}
			in, ok := inputFromItem(it)
			if p.side != nil && ok {
				e.actorFor(p.session("")).enqueue(in)
			}
			if p.bot == nil {
				continue // what waits for a task starts with it (restoreTasks)
			}
			bot := *p.bot
			if it.Kind == domain.KindRoutineRun {
				if in, ok = e.waitingRunFromItem(ctx, it); ok {
					e.restored[in.runID] = true
				}
			}
			if !ok {
				it.Status = domain.ItemCancelled
				_ = e.Writer.Update(ctx, &it)
				continue
			}
			if in.routine != nil && runsBeside(*in.routine, bot) {
				e.actorFor(domain.RoutineSession(bot.ID, in.routine.ID)).enqueue(in)
				continue
			}
			if _, ok := byBot[bot.ID]; !ok {
				bots = append(bots, bot.ID)
			}
			byBot[bot.ID] = append(byBot[bot.ID], in)
		}
	}
	for _, id := range bots {
		ins := byBot[id]
		slices.SortStableFunc(ins, func(x, y *input) int { return cmp.Compare(x.seq, y.seq) })
		for _, in := range e.restoreOrder(ctx, id, ins) {
			e.actorFor(domain.ChatSession(id)).enqueue(in)
		}
	}
	return nil
}

// waitingRunFromItem makes the input of a routine run that had not begun. It
// is false when the run ended, or the routine is gone or off.
func (e *Engine) waitingRunFromItem(ctx context.Context, it domain.Item) (*input, bool) {
	var d domain.RoutineRunData
	if json.Unmarshal(it.Data, &d) != nil {
		return nil, false
	}
	run, err := e.Store.RoutineRun(ctx, d.RunID)
	if err != nil || run.Status != domain.RunRunning {
		return nil, false
	}
	r, err := e.Store.Routine(ctx, d.RoutineID)
	if err != nil || !r.Enabled && run.Trigger != domain.TriggerManual {
		return nil, false
	}
	in := routineInput(it, r, run, d)
	e.runTakesUpAgain(ctx, in)
	return in, true
}

// RunRestored implements routines.Enqueuer.
func (e *Engine) RunRestored(runID string) bool { return e.restored[runID] }

func routineInput(it domain.Item, r domain.Routine, run domain.RoutineRun, d domain.RoutineRunData) *input {
	text := domain.Deref(it.Text)
	if c := domain.Deref(d.Context); c != "" {
		text += "\n\n" + c
	}
	return &input{kind: domain.TurnByRoutine, message: message{itemID: it.ID, seq: it.Seq, text: text}, routine: &r, runID: run.ID, senders: run.Senders,
		runTrigger: d.Trigger, scheduledFor: d.ScheduledFor}
}

// Stop cancels running turns, closes runtimes and waits for the actors. The
// next Start goes on with the turns (restart.go) and with what is sent to the
// engine from now on: it waits in the store.
func (e *Engine) Stop() {
	defer e.closeReviewers()
	e.mu.Lock() // whoever holds it can count on wg until it lets go
	e.cancel()
	e.mu.Unlock()
	e.wg.Wait()
}

// spawn runs f on a goroutine that Stop waits for. It is false when the engine
// has stopped: then f does not run.
func (e *Engine) spawn(f func()) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.ctx.Err() != nil {
		return false
	}
	e.wg.Go(f)
	return true
}

// whileRunning ends the context of a question that a request asks a brain
// beside the turns, with ErrStopped as its cause, when the engine stops.
func (e *Engine) whileRunning(ctx context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancelCause(ctx)
	// AfterFunc calls on a goroutine of its own, also for a stop that is over:
	// without this check the caller could start its question first.
	if e.ctx.Err() != nil {
		cancel(ErrStopped)
		return ctx, func() {}
	}
	off := context.AfterFunc(e.ctx, func() { cancel(ErrStopped) })
	return ctx, func() { off(); cancel(nil) }
}

// actorFor returns the actor of a session, and starts it when there is none.
// After Stop it is one that has ended already and takes nothing.
func (e *Engine) actorFor(s domain.Session) *actor {
	e.mu.Lock()
	defer e.mu.Unlock()
	if a, ok := e.actors[s]; ok {
		return a
	}
	a := newActor(e, s, e.ctx)
	if e.ctx.Err() != nil {
		a.drained = true
		close(a.done)
		return a
	}
	e.actors[s] = a
	e.wg.Go(a.run)
	return a
}

func (e *Engine) existingActor(s domain.Session) *actor {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.actors[s]
}

// --- public operations ---

// MessageInput is a user message.
type MessageInput struct {
	Text        string
	Attachments []domain.AttachmentRef
	Voice       bool
	ClientID    string
	Mentions    []domain.Mention
	// ReplyTo is the id of the message this one answers ("" = none).
	ReplyTo string
	// ReplyQuote is the part of that message the user selected ("" = all of it).
	ReplyQuote string
	// Quotes are more quoted passages, each with a comment.
	Quotes []QuoteInput
	// Source marks a message that came in through a channel (Telegram,
	// email). Nil for messages typed in an Acorn app.
	Source *domain.MessageSource
	// Prepared and Others: see domain.UserMessageData.
	Prepared bool
	Others   string
	// Hold keeps the message for the chat's own session: it is about to be
	// steered or sent now (ReleaseMessage ends it).
	Hold bool
}

// SendUserMessage adds a user message to a bot's thread and queues it.
func (e *Engine) SendUserMessage(ctx context.Context, botID string, m MessageInput) (domain.Item, error) {
	bot, err := e.Store.Bot(ctx, botID)
	if err != nil {
		return domain.Item{}, err
	}
	it, msg, repeat, err := e.newMessage(ctx, bot.ThreadID, m)
	if err != nil || repeat {
		return it, err
	}
	if m.Source == nil {
		_ = e.Store.MarkRead(ctx, bot.ThreadID, it.Seq) // the user saw everything before writing
	}
	e.actorFor(domain.ChatSession(bot.ID)).enqueue(&input{kind: domain.TurnByUser, message: msg, hold: m.Hold})
	return it, nil
}

// Cancel stops the running turn of a bot, and what it answers beside it.
func (e *Engine) Cancel(ctx context.Context, botID string) bool {
	stopped := false
	_, actors := e.chatSessions(botID)
	for _, a := range actors {
		stopped = a.cancelTurn() || stopped
	}
	return stopped
}

// RemoveQueued removes a waiting message from the queue of a session.
func (e *Engine) RemoveQueued(ctx context.Context, s domain.Session, itemID string) error {
	a := e.queueActor(s, itemID)
	if a == nil || !a.removeQueued(itemID) {
		return ErrNotQueued
	}
	it, err := e.Store.Item(ctx, itemID)
	if err != nil {
		return err
	}
	it.Status = domain.ItemCancelled
	if err := e.Writer.Update(ctx, &it); err != nil {
		return err
	}
	a.publishStatus()
	return nil
}

// SwitchBrain changes a bot's brain. The handoff happens before the next
// turn (right away when the bot is idle).
func (e *Engine) SwitchBrain(ctx context.Context, botID string, brain runtime.Brain) (domain.Bot, error) {
	bot, err := e.Store.Bot(ctx, botID)
	if err != nil {
		return bot, err
	}
	if brainEqual(bot.Brain, brain) {
		return bot, nil
	}
	if !e.CanRun(brain) {
		return bot, ErrNoRuntime
	}
	var from runtime.Brain
	if err := e.Store.UpdateBot(ctx, botID, func(b *domain.Bot) error {
		from = b.Brain
		b.Brain, b.UpdatedAt = brain, domain.Now()
		return nil
	}); err != nil {
		return bot, err
	}
	e.actorFor(domain.ChatSession(bot.ID)).requestSwitch(from, brain)
	bot, err = e.Store.Bot(ctx, botID)
	if err == nil {
		e.Decorate(&bot)
	}
	return bot, err
}

// BotRemoved stops a deleted bot's actor and cancels its approvals.
func (e *Engine) BotRemoved(ctx context.Context, botID string) {
	e.mu.Lock()
	var stop []*actor
	for k, a := range e.actors {
		if a.BotID == botID {
			stop = append(stop, a)
			delete(e.actors, k)
		}
	}
	e.mu.Unlock()
	for _, a := range stop {
		a.stop()
	}
	e.tasksOfDeletedBot(ctx, botID)
	e.Approvals.CancelPending(ctx, botID)
	_ = e.Store.DeleteRuntimeSessions(ctx, botID, "")
	e.dropState(ctx, commandsKey(botID))
	e.dropState(ctx, besideNewsPrefix+botID)
	e.dropState(ctx, frontToldPrefix+botID)
	e.forgetSession(ctx, botID)
}

// StatusOf returns the live status of a bot.
func (e *Engine) StatusOf(bot domain.Bot) domain.BotStatus {
	st := e.withFronts(bot.ID, e.chatStatus(bot))
	st.Beside = e.besideRuns(bot.ID)
	return st
}

func (e *Engine) chatStatus(bot domain.Bot) domain.BotStatus {
	if a := e.existingActor(domain.ChatSession(bot.ID)); a != nil {
		st := a.status()
		if st.State != domain.StateIdle {
			return st
		}
	}
	if !e.CanRun(bot.Brain) {
		return domain.BotStatus{State: domain.StateOffline, Detail: domain.Ptr("No installed brain can run " + BrainLabel(bot.Brain) + ".")}
	}
	if a := e.existingActor(domain.ChatSession(bot.ID)); a != nil {
		return a.status()
	}
	return domain.BotStatus{State: domain.StateIdle}
}

// Decorate fills live fields (status) of bots for API responses.
func (e *Engine) Decorate(bots ...*domain.Bot) {
	for _, b := range bots {
		b.Status = e.StatusOf(*b)
		b.Context = e.ContextOf(context.Background(), b.ID)
		b.FallbackNow = e.fallbackNow(context.Background(), b.ID)
	}
}

// EnqueueRoutine implements routines.Enqueuer.
func (e *Engine) EnqueueRoutine(ctx context.Context, r domain.Routine, run domain.RoutineRun) error {
	bot, err := e.Store.Bot(ctx, r.BotID)
	if err != nil {
		return fmt.Errorf("the routine's bot is gone: %w", err)
	}
	beside := runsBeside(r, bot)
	data := domain.RoutineRunData{Beside: beside, RoutineID: r.ID, RoutineName: r.Name, ScheduledFor: run.ScheduledFor,
		RunID: run.ID, Trigger: run.Trigger, Detail: run.Detail, Context: domain.StrPtr(run.Context)}
	it := domain.Item{ThreadID: bot.ThreadID, Kind: domain.KindRoutineRun, Author: threads.RoutineAuthor(r.ID, r.Name),
		Status: domain.ItemQueued, Text: domain.Ptr(r.Prompt), Data: domain.MustJSON(data)}
	if err := e.Writer.Create(ctx, &it); err != nil {
		return err
	}
	e.Routines.SetRunItem(ctx, run.ID, it.ID)
	session := domain.ChatSession(bot.ID)
	if beside {
		session = domain.RoutineSession(bot.ID, r.ID)
	}
	in := routineInput(it, r, run, data)
	if c, ok := e.runsAgain.LoadAndDelete(run.ID); ok {
		// Called inside resume, which holds resumeMu.
		in.again = c.(*continuation)
		e.resuming[in.again.Item] = in
		e.saveState(ctx, runAgainPrefix+run.ID, in.again)
	}
	e.actorFor(session).enqueue(in)
	return nil
}

// StopRoutineRun implements routines.Enqueuer: it cancels the turn of a
// routine run, or takes a waiting run out of the queue.
func (e *Engine) StopRoutineRun(ctx context.Context, botID, runID string) bool {
	if runID == "" {
		return false
	}
	a := e.actorOfRun(botID, runID)
	tasks := e.stopRunTasks(ctx, botID, runID)
	if a == nil {
		if tasks {
			e.finishStoppedRun(ctx, runID)
		}
		return tasks
	}
	runs := false
	a.cancelTurnIf(func(t *turnState) bool { runs = t.in.runID == runID; return runs })
	if runs {
		return true
	}
	in := a.removeQueuedRun(runID)
	if in == nil {
		if tasks {
			e.finishStoppedRun(ctx, runID)
		}
		return tasks
	}
	if it, err := e.Store.Item(ctx, in.itemID); err == nil {
		it.Status = domain.ItemCancelled
		_ = e.Writer.Update(ctx, &it)
	}
	a.publishStatus()
	e.giveUp(ctx, in)
	var itemID *string
	if in.itemID != "" {
		itemID = &in.itemID
	}
	e.Routines.FinishRun(ctx, runID, routines.RunResult{Cancelled: true, ItemID: itemID, Reason: "Stopped before it started."})
	return true
}

// PostRoutineNote implements routines.Enqueuer: a short info line in the
// bot's thread (not news, it does not move the bot up).
func (e *Engine) PostRoutineNote(ctx context.Context, botID, code, text string) error {
	bot, err := e.Store.Bot(ctx, botID)
	if err != nil {
		return err
	}
	it := domain.Item{ThreadID: bot.ThreadID, Kind: domain.KindSystem, Author: threads.SystemAuthor(),
		Status: domain.ItemDone, Text: &text, Data: domain.MustJSON(domain.SystemData{Level: "info", Code: domain.StrPtr(code)})}
	return e.Writer.Create(ctx, &it)
}

// RunLost implements routines.Enqueuer. A run that has its card with
// "Continue" already gets no second line that says the same.
func (e *Engine) RunLost(ctx context.Context, botID, runID, text string) error {
	if _, hasCard := e.lostRuns.LoadAndDelete(runID); hasCard {
		return nil
	}
	return e.PostRoutineNote(ctx, botID, "routine_lost", text)
}

// SendSystem queues a system input (e.g. "a file arrived") for a bot.
func (e *Engine) SendSystem(ctx context.Context, botID, text string) error {
	if _, err := e.Store.Bot(ctx, botID); err != nil {
		return err
	}
	e.actorFor(domain.ChatSession(botID)).enqueue(&input{kind: domain.TurnBySystem, message: message{text: text}})
	return nil
}

// CurrentTrigger reports the kind of input a session works on.
func (e *Engine) CurrentTrigger(s domain.Session) domain.TurnTrigger {
	if a := e.existingActor(s); a != nil {
		if in := a.currentInput(); in != nil {
			return in.kind
		}
	}
	return ""
}

// CurrentTurn returns the running turn id of a session ("" when idle).
func (e *Engine) CurrentTurn(s domain.Session) string {
	if a := e.existingActor(s); a != nil {
		return a.currentTurnID()
	}
	return ""
}

// TurnOver is closed when a turn of a session does not run (any more).
func (e *Engine) TurnOver(s domain.Session, turnID string) <-chan struct{} {
	if a := e.existingActor(s); a != nil {
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.turn != nil && a.turn.id == turnID {
			return a.turn.over
		}
	}
	over := make(chan struct{})
	close(over)
	return over
}

// CurrentInputItem returns the item of the input a session works on
// (the user's message, the bot message or the routine marker), "" when
// idle or for a system notice.
func (e *Engine) CurrentInputItem(s domain.Session) string {
	if a := e.existingActor(s); a != nil {
		if in := a.currentInput(); in != nil {
			return in.itemID
		}
	}
	return ""
}

// ApprovalChanged shows a request where its bot works.
func (e *Engine) ApprovalChanged(r domain.ApprovalRequest) {
	p, err := e.placeOf(context.Background(), r.ThreadID)
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			e.Log.Error("engine: show a request for approval", "request", r.ID, "err", err)
		}
		return
	}
	if p.task != nil {
		e.taskApproval(p.task.ID, r)
	}
	a := e.existingActor(p.session(r.BotID))
	if b := e.besideOfTurn(r.BotID, r.TurnID); b != nil {
		a = b
	} else if f := e.frontOfTurn(r.BotID, r.TurnID); f != nil {
		a = f
	}
	if a == nil {
		return
	}
	a.approvalChanged(r.ID, r.State == domain.ApprovalPending, r.Kind == approvals.KindQuestion)
}

// BrainLabel names a brain for people, e.g. "claude-acp (claude-opus-5-5)".
func BrainLabel(b runtime.Brain) string {
	name := b.AgentID
	if b.Kind == runtime.BrainAPI {
		name = b.Provider
	}
	if name == "" {
		name = string(b.Kind)
	}
	if b.Model != "" {
		return name + " (" + b.Model + ")"
	}
	return name
}

func brainEqual(a, b runtime.Brain) bool {
	if a.Kind != b.Kind || a.AgentID != b.AgentID || a.Provider != b.Provider || a.Model != b.Model {
		return false
	}
	if len(a.Options) != len(b.Options) {
		return false
	}
	for k, v := range a.Options {
		if b.Options[k] != v {
			return false
		}
	}
	return true
}
