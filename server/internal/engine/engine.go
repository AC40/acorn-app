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
	"acorn/internal/tools"
	"acorn/internal/usage"
)

type RoutineSink interface {
	SetRunItemLocked(ctx context.Context, runID, itemID string)
	FinishRun(ctx context.Context, runID string, res routines.RunResult)
	RetryRun(ctx context.Context, runID string, beforeEnqueue func(newRunID string)) (domain.RoutineRun, error)
}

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
	Sites     SiteGate
	Spending  Spending
	LimitNote func(ctx context.Context, botID string) string
	Log       *slog.Logger
}

type UsageRecorder interface {
	Record(ctx context.Context, ev usage.Event)
}

type Config struct {
	Factories                []runtime.Factory
	BaseURL                  string
	CancelGrace              time.Duration
	TasksRunning             int
	FreeAfter                time.Duration
	Now                      func() time.Time
	BinDir                   string
	Sandbox                  func(botDir string) runtime.WrapFunc
	Extensions               []Extension
	ResumeDelay, ResumeStart time.Duration
	LimitReset               func(ctx context.Context, b runtime.Brain) *time.Time
	BrainReady               func(ctx context.Context, b runtime.Brain) bool
	BrainVersion             func(b runtime.Brain) string
	SourceName               func(ctx context.Context, kind runtime.BrainKind, id string) string
	ReviewDir                string
	SmallBrain               func(ctx context.Context, b runtime.Brain) runtime.Brain
	Tools                    func(ctx context.Context, botID string) ([]tools.Tool, error)
	ConnectionTools          func(ctx context.Context, connID string) []string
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
		c.Now = domain.Now
	}
	c.BaseURL = strings.TrimRight(c.BaseURL, "/")
}

type Engine struct {
	Deps
	cfg      Config
	evidence *evidence.Finder

	mu       sync.Mutex
	actors   map[domain.Session]*actor
	groups   map[string]*groupRunner
	ctx      context.Context
	cancel   context.CancelFunc
	wg       sync.WaitGroup
	pairs    pairGuard
	suggest  suggester
	restored sync.Map
	besideMu sync.Mutex
	besideN  int
	newsMu   sync.Mutex
	tasks    taskBoard
	siteAsks siteAsks

	resumeMu   sync.Mutex
	resuming   map[string]*input
	resumeWake chan struct{}
	runsAgain  sync.Map
	wakesAgain sync.Map
	lostRuns   sync.Map
	contexts   contextStore
	sideMu     sync.Mutex
	askMu      sync.Mutex
	reviews    reviewPool
	newTools   sync.Map
}

var (
	ErrNoRuntime = errors.New("no installed brain can run this bot")
	ErrNotQueued = errors.New("the message is not waiting in the queue")
	ErrHopLimit  = errors.New("too many messages passed between bots in a row")
	ErrStopped   = errors.New("the server is stopping")
	ErrSelf      = errors.New("a bot cannot message itself")
)

func New(ref *Ref, d Deps, cfg Config) *Engine {
	cfg.defaults()
	deps.Check("engine", d, "Log")
	if d.Log == nil {
		d.Log = slog.Default()
	}
	e := &Engine{Deps: d, cfg: cfg, evidence: evidence.New(d.Store, d.Files, d.Approvals),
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

func (e *Engine) CanRun(b runtime.Brain) bool { return e.factoryFor(b) != nil }

func (e *Engine) Start(ctx context.Context) error {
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
	e.goOnAfterRestart(ctx, cut)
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
				continue
			}
			bot := *p.bot
			if it.Kind == domain.KindRoutineRun {
				if in, ok = e.waitingRunFromItem(ctx, it); ok {
					e.restored.Store(in.runID, true)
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
	if err != nil {
		return nil, false
	}
	ts, err := e.Store.RoutineTriggers(ctx, r.ID)
	if err != nil || !r.Enabled && run.Trigger != domain.TriggerManual && !routines.EndedByItself(r, ts) {
		return nil, false
	}
	in := routineInput(it, r, run, d)
	e.runTakesUpAgain(ctx, in)
	return in, true
}

func (e *Engine) RunRestored(runID string) bool {
	_, ok := e.restored.Load(runID)
	return ok
}

func routineInput(it domain.Item, r domain.Routine, run domain.RoutineRun, d domain.RoutineRunData) *input {
	text := domain.Deref(it.Text)
	if c := domain.Deref(d.Context); c != "" {
		text += "\n\n" + c
	}
	return &input{kind: domain.TurnByRoutine, message: message{itemID: it.ID, seq: it.Seq, text: text}, routine: &r, runID: run.ID, senders: run.Senders,
		runTrigger: d.Trigger, scheduledFor: d.ScheduledFor}
}

func (e *Engine) Stop() {
	defer e.closeReviewers()
	e.refuseNewWork()
	e.wg.Wait()
}

func (e *Engine) refuseNewWork() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.cancel()
}

func (e *Engine) spawn(f func()) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.ctx.Err() != nil {
		return false
	}
	e.wg.Go(f)
	return true
}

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

type MessageInput struct {
	Text            string
	Attachments     []domain.AttachmentRef
	Voice           bool
	ClientID        string
	Mentions        []domain.Mention
	ReplyTo         string
	ReplyQuote      string
	Quotes          []QuoteInput
	Source          *domain.MessageSource
	NotTypedByUser  bool
	WordsOfOthersIn string
	Hold            bool
}

func (e *Engine) WordsOfPage(ctx context.Context, p domain.Page, m MessageInput) MessageInput {
	m.NotTypedByUser = true
	if since, ok := e.Approvals.ReadOutside(ctx, p.BotID); ok && !p.UpdatedAt.Before(since) {
		m.WordsOfOthersIn = "Page “" + p.Title + "”"
	}
	return m
}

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
		_ = e.Store.MarkRead(ctx, bot.ThreadID, it.Seq)
	}
	e.actorFor(domain.ChatSession(bot.ID)).enqueue(&input{kind: domain.TurnByUser, message: msg, hold: m.Hold})
	return it, nil
}

func (e *Engine) Cancel(ctx context.Context, botID string) bool {
	stopped := false
	_, actors := e.chatSessions(botID)
	for _, a := range actors {
		stopped = a.cancelTurn() || stopped
	}
	return stopped
}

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

func (e *Engine) Decorate(bots ...*domain.Bot) {
	for _, b := range bots {
		b.Status = e.StatusOf(*b)
		b.Context = e.ContextOf(context.Background(), b.ID)
		b.FallbackNow = e.fallbackNow(context.Background(), b.ID)
	}
}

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
	e.Routines.SetRunItemLocked(ctx, run.ID, it.ID)
	session := domain.ChatSession(bot.ID)
	if beside {
		session = domain.RoutineSession(bot.ID, r.ID)
	}
	in := routineInput(it, r, run, data)
	if again, ok := e.runsAgain.LoadAndDelete(run.ID); ok {
		e.takeUpRunLocked(ctx, in, again.(*continuation))
	}
	e.actorFor(session).enqueue(in)
	return nil
}

func (e *Engine) takeUpRunLocked(ctx context.Context, in *input, again *continuation) {
	in.again = again
	e.resuming[again.Item] = in
	e.saveState(ctx, runAgainPrefix+in.runID, again)
}

func (e *Engine) StopRoutineRun(ctx context.Context, botID, runID string) bool {
	if runID == "" {
		return false
	}
	a := e.actorOfRun(botID, runID)
	held := a != nil && a.stopRunInput(runID)
	tasks := e.stopRunTasks(ctx, botID, runID)
	if held {
		a.cancelTurnIf(func(t *turnState) bool { return t.in.runID == runID })
		return true
	}
	var in *input
	if a != nil {
		in = a.removeQueuedRun(runID)
	}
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

func (e *Engine) PostRoutineNote(ctx context.Context, botID, code, text string) error {
	bot, err := e.Store.Bot(ctx, botID)
	if err != nil {
		return err
	}
	it := domain.Item{ThreadID: bot.ThreadID, Kind: domain.KindSystem, Author: threads.SystemAuthor(),
		Status: domain.ItemDone, Text: &text, Data: domain.MustJSON(domain.SystemData{Level: "info", Code: domain.StrPtr(code)})}
	return e.Writer.Create(ctx, &it)
}

func (e *Engine) RunLost(ctx context.Context, botID, runID, text string) error {
	if _, hasCard := e.lostRuns.LoadAndDelete(runID); hasCard {
		return nil
	}
	return e.PostRoutineNote(ctx, botID, "routine_lost", text)
}

func (e *Engine) SendSystem(ctx context.Context, botID, text string) error {
	if _, err := e.Store.Bot(ctx, botID); err != nil {
		return err
	}
	e.actorFor(domain.ChatSession(botID)).enqueue(&input{kind: domain.TurnBySystem, message: message{text: text}})
	return nil
}

func (e *Engine) CurrentTrigger(s domain.Session) domain.TurnTrigger {
	if a := e.existingActor(s); a != nil {
		if in := a.currentInput(); in != nil {
			return in.kind
		}
	}
	return ""
}

func (e *Engine) CurrentTurn(s domain.Session) string {
	if a := e.existingActor(s); a != nil {
		return a.currentTurnID()
	}
	return ""
}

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

func (e *Engine) CurrentInputItem(s domain.Session) string {
	if a := e.existingActor(s); a != nil {
		if in := a.currentInput(); in != nil {
			return in.itemID
		}
	}
	return ""
}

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
