package engine

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/features"
	"acorn/internal/routines"
	"acorn/internal/store"
	"acorn/internal/threads"
	"acorn/internal/tools"
)

// Background tasks. A task is one job with a thread and an agent session of
// its own, so that the bot stays free to talk. It runs as a bot (the worker)
// on an actor with the key botID#taskID. The database holds the truth: the
// states, the results and which results the owner has read. The board below
// only keeps what is live.
//
// The way of a task: StartTasks stores it as queued; dispatchTasks starts it
// when a place is free; taskTurnEnded (or the end of a command) puts it in a
// final state; wakeLocked queues one turn for the owner in which it reads
// the results of the batch (collectResults).

// TaskHeader carries the task id on the MCP requests of a task's session.
const TaskHeader = "X-Acorn-Task"

const (
	triggerTask        = "task"         // the work of a task, in its own thread
	triggerTaskResults = "task_results" // the owner reads the results
)

const (
	maxTaskResult  = 16 << 10
	maxTaskResumes = 3
	// maxResultChars is how much of one result the owner gets at once; the
	// rest is there with task_read.
	maxResultChars = 8000
)

// ErrBadTask is returned for a task request that cannot work.
var ErrBadTask = errors.New("invalid task")

func badTask(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrBadTask, fmt.Sprintf(format, a...))
}

func taskSuffix(taskID string) string {
	if taskID == "" {
		return ""
	}
	return "#" + taskID
}

func taskKey(botID, taskID string) string { return botID + taskSuffix(taskID) }

// CallKey is the actor key of the session a tool call came from: the bot's
// own chat, its session in a group, or one of its tasks.
func CallKey(botID, groupID, taskID string) string {
	if taskID != "" {
		return taskKey(botID, taskID)
	}
	return actorKey(botID, groupID)
}

// SetSession writes the session of an actor key into the headers of a
// request, and nothing else that names one.
func SetSession(h http.Header, key string) {
	for _, k := range []string{GroupHeader, TaskHeader, tools.RoutineHeader, tools.SideHeader} {
		h.Del(k)
	}
	if _, id, ok := strings.Cut(key, "#"); ok {
		h.Set(TaskHeader, id)
		return
	}
	_, rest, _ := strings.Cut(key, "@")
	if id, ok := strings.CutPrefix(rest, tools.RoutineSession); ok {
		h.Set(tools.RoutineHeader, id)
	} else if id, ok := strings.CutPrefix(rest, tools.SideSession); ok {
		h.Set(tools.SideHeader, id)
	} else if rest != "" {
		h.Set(GroupHeader, rest)
	}
}

// taskBoard is the live side of the tasks.
type taskBoard struct {
	// mu makes changes of task states one at a time. It is taken before the
	// lock of an actor, never after it.
	mu sync.Mutex

	liveMu sync.Mutex
	live   map[string]*taskLive
}

type taskLive struct {
	activity string
	steps    int
	approval string             // the pending approval request
	stopBy   string             // who asked to stop it
	retry    bool               // started again by hand (not after a restart)
	late     *input             // an answer of the user that came after the task ended
	cancel   context.CancelFunc // ends a command
	lastPub  time.Time
	pubTimer bool
}

func (b *taskBoard) get(id string) *taskLive {
	if b.live == nil {
		b.live = map[string]*taskLive{}
	}
	l := b.live[id]
	if l == nil {
		l = &taskLive{}
		b.live[id] = l
	}
	return l
}

func (b *taskBoard) with(id string, fn func(l *taskLive)) {
	b.liveMu.Lock()
	defer b.liveMu.Unlock()
	fn(b.get(id))
}

func (b *taskBoard) drop(id string) {
	b.liveMu.Lock()
	defer b.liveMu.Unlock()
	delete(b.live, id)
}

func (b *taskBoard) peek(id string) (taskLive, bool) {
	b.liveMu.Lock()
	defer b.liveMu.Unlock()
	if l := b.live[id]; l != nil {
		return *l, true
	}
	return taskLive{}, false
}

// --- reading ---

// decorateTask fills in the live fields.
func (e *Engine) decorateTask(t domain.Task) domain.Task {
	if t.State != domain.TaskRunning {
		return t
	}
	if l, ok := e.tasks.peek(t.ID); ok {
		if l.activity != "" {
			t.Activity = l.activity
		}
		t.Steps += l.steps
		if l.approval != "" {
			t.State, t.ApprovalID = domain.TaskWaiting, domain.Ptr(l.approval)
		}
	}
	if a := e.existingActor(taskKey(t.WorkerID, t.ID)); a != nil {
		t.CanSteer = a.status().CanSteer
	}
	return t
}

// Task returns a task with its live state.
func (e *Engine) Task(ctx context.Context, id string) (domain.Task, error) {
	t, err := e.Store.Task(ctx, id)
	if err != nil {
		return t, err
	}
	return e.decorateTask(t), nil
}

// Tasks lists tasks with their live state.
func (e *Engine) Tasks(ctx context.Context, f store.TaskFilter) ([]domain.Task, error) {
	ts, err := e.Store.Tasks(ctx, f)
	for i := range ts {
		ts[i] = e.decorateTask(ts[i])
	}
	return ts, err
}

func (e *Engine) publishTask(t domain.Task) {
	e.Bus.Publish(events.TypeTaskUpdated, e.decorateTask(t))
}

// --- starting ---

// TaskStart is a request to start a batch.
type TaskStart struct {
	OwnerID string
	GroupID string // the group chat the call came from
	Specs   []domain.TaskSpec
	Report  string
	ByUser  bool
	// Message carries the files and mentions of the user's message.
	Message *MessageInput
}

// StartTasks stores a batch, shows its card in the chat and starts what fits.
func (e *Engine) StartTasks(ctx context.Context, req TaskStart) ([]domain.Task, error) {
	if err := features.Check(ctx, e.Store, features.Tasks); err != nil {
		return nil, err
	}
	owner, err := e.Store.Bot(ctx, req.OwnerID)
	if err != nil {
		return nil, err
	}
	switch {
	case len(req.Specs) == 0:
		return nil, badTask("give at least one task")
	case len(req.Specs) > domain.TaskMaxPerCall:
		return nil, badTask("at most %d tasks in one call; start the most important ones first", domain.TaskMaxPerCall)
	}
	chatThread := owner.ThreadID
	if req.GroupID != "" {
		g, err := e.Store.Group(ctx, req.GroupID)
		if err != nil {
			return nil, err
		}
		if !isMember(g, owner.ID) {
			return nil, badTask("you are not in this group anymore")
		}
		chatThread = g.ThreadID
	}
	report := cmp.Or(req.Report, domain.ReportAll)
	by := "bot"
	if req.ByUser {
		by, report = "user", domain.ReportUser
	} else if report != domain.ReportAll && report != domain.ReportEach {
		return nil, badTask("report must be all or each")
	}
	now := e.cfg.Now()
	batch, card := domain.NewID(), domain.NewID()
	var origin domain.TaskOrigin
	turnID := ""
	if !req.ByUser {
		if a := e.existingActor(CallerKey(ctx, owner.ID, req.GroupID, "")); a != nil {
			turnID = a.currentTurnID()
			origin = originOf(a.currentInput(), turnID)
			origin.Beside = a.beside != ""
		}
	}
	ts := make([]domain.Task, 0, len(req.Specs))
	for i, sp := range req.Specs {
		t := domain.Task{ID: domain.NewID(), BatchID: batch, OwnerID: owner.ID, WorkerID: owner.ID, GroupID: domain.StrPtr(req.GroupID),
			ThreadID: domain.NewID(), CardItemID: card, Kind: domain.TaskAgent, Prompt: strings.TrimSpace(sp.Prompt),
			StartedBy: by, Report: report, State: domain.TaskQueued, CreatedAt: now, UpdatedAt: now, Origin: origin}
		n := i + 1
		worker := owner
		if h := strings.TrimPrefix(strings.TrimSpace(sp.Bot), "@"); h != "" {
			if worker, err = e.Store.Bot(ctx, h); err != nil {
				return nil, badTask("task %d: there is no bot @%s", n, h)
			}
			if worker.ID != owner.ID && !req.ByUser && !owner.Permissions.MessageBots {
				return nil, badTask("task %d: you may not give work to other bots", n)
			}
			t.WorkerID = worker.ID
		}
		if cmd := strings.TrimSpace(sp.Command); cmd != "" {
			if t.Prompt != "" {
				return nil, badTask("task %d: give a prompt or a command, not both", n)
			}
			if !worker.Permissions.Shell {
				return nil, badTask("task %d: @%s may not use the shell", n, worker.Handle)
			}
			if t.WorkerID != owner.ID {
				return nil, badTask("task %d: a command runs on your own computer; give another bot a prompt instead", n)
			}
			if sp.TimeoutMinutes < 0 || sp.TimeoutMinutes > 24*60 {
				return nil, badTask("task %d: timeoutMinutes must be between 1 and 1440", n)
			}
			t.Kind, t.Prompt, t.TimeoutMinutes = domain.TaskCommand, cmd, cmp.Or(sp.TimeoutMinutes, 120)
		} else {
			if t.Prompt == "" {
				return nil, badTask("task %d has no prompt", n)
			}
			switch sp.Context {
			case "", "none":
			case "chat":
				t.WithChat = true
			default:
				return nil, badTask("task %d: context must be chat, none or left out", n)
			}
			if sp.Brain != nil {
				if !e.CanRun(*sp.Brain) {
					return nil, badTask("task %d: no installed brain can run %s", n, BrainLabel(*sp.Brain))
				}
				t.Brain = sp.Brain
			}
		}
		if t.Title = strings.TrimSpace(sp.Title); t.Title == "" {
			t.Title = shortTitle(t.Prompt)
		}
		t.Title = domain.Truncate(oneLine(t.Title), 90)
		ts = append(ts, t)
	}

	e.tasks.mu.Lock()
	open, err := e.Store.Tasks(ctx, store.TaskFilter{OwnerID: owner.ID, States: openTaskStates})
	if err == nil && len(open)+len(ts) > domain.TaskMaxOpen {
		err = badTask("%d tasks are open already and the limit is %d; wait for results or stop some", len(open), domain.TaskMaxOpen)
	}
	if err == nil {
		err = e.Store.CreateTasks(ctx, ts)
	}
	e.tasks.mu.Unlock()
	if err != nil {
		return nil, err
	}

	ids := make([]string, len(ts))
	titles := make([]string, len(ts))
	bg := context.WithoutCancel(ctx)
	for i, t := range ts {
		ids[i], titles[i] = t.ID, t.Title
		if t.Kind == domain.TaskAgent {
			e.writeTaskMessage(bg, t, owner, t.Prompt, req.Message, req.ByUser, taskQuoted{})
		}
	}
	author := threads.BotAuthor(owner)
	if req.ByUser {
		author = threads.UserAuthor()
	}
	it := domain.Item{ID: card, ThreadID: chatThread, TurnID: domain.StrPtr(turnID), Kind: domain.KindTasks, Author: author,
		Status: domain.ItemDone, Text: domain.Ptr(strings.Join(titles, "\n")),
		Data: domain.MustJSON(domain.TasksData{BatchID: batch, TaskIDs: ids, StartedBy: by})}
	if err := e.Writer.Create(bg, &it); err != nil {
		e.Log.Error("engine: task card", "err", err)
	}
	for _, t := range ts {
		e.publishTask(t)
	}
	if e.Approvals != nil {
		from := CallerKey(ctx, owner.ID, req.GroupID, "")
		for _, t := range ts {
			if !req.ByUser || t.WithChat {
				// The job is in the words of a session that may have read outside text.
				e.Approvals.PassMarks(bg, from, taskKey(t.WorkerID, t.ID), t.WorkerID)
			}
		}
	}
	e.dispatchTasks()
	for i := range ts {
		if t, err := e.Task(ctx, ts[i].ID); err == nil {
			ts[i] = t
		}
	}
	return ts, nil
}

var openTaskStates = []string{domain.TaskQueued, domain.TaskRunning}
var endedTaskStates = []string{domain.TaskDone, domain.TaskFailed, domain.TaskStopped}

// originOf says who waits for the turn of in, so that the turn with the
// results can answer them.
func originOf(in *input, turnID string) domain.TaskOrigin {
	if in == nil {
		return domain.TaskOrigin{}
	}
	if in.kind == triggerTaskResults {
		return in.origin // still the same debt
	}
	o := domain.TaskOrigin{ID: cmp.Or(in.itemID, turnID), Trigger: in.kind, InputItemID: in.itemID, Hops: in.hops}
	if in.runID != "" {
		o.RunID, o.RunTrigger = in.runID, in.runTrigger
		if in.routine != nil {
			o.RoutineID = in.routine.ID
		}
	}
	if in.expectsReply {
		o.FromBotID, o.ReplyToItemID = in.fromBotID, in.replyToItemID
	}
	if in.source != nil && in.source.Kind == domain.SourceTelegram {
		o.Source = in.source
	}
	return o
}

// taskQuoted is what a message in a task refers to.
type taskQuoted struct {
	reply  *domain.ReplyRef
	quotes []domain.Quote
}

// taskQuotes checks what a new message refers to: messages of the task's own
// thread, or lines of files.
func (e *Engine) taskQuotes(ctx context.Context, t domain.Task, m MessageInput) (q taskQuoted, err error) {
	in := domain.Bot{ThreadID: t.ThreadID}
	if q.reply, err = e.replyRef(ctx, in, m.ReplyTo, m.ReplyQuote); err == nil {
		q.quotes, err = e.quoteRefs(ctx, in, m.Quotes)
	}
	return q, err
}

// writeTaskMessage puts what the owner or the user says into the task's
// thread. It waits there (queued) until a turn takes it.
func (e *Engine) writeTaskMessage(ctx context.Context, t domain.Task, from domain.Bot, text string, m *MessageInput, byUser bool, q taskQuoted) domain.Item {
	it := domain.Item{ThreadID: t.ThreadID, Status: domain.ItemQueued, Text: &text}
	if byUser {
		d := domain.UserMessageData{Attachments: []domain.AttachmentRef{}}
		if m != nil {
			d.Attachments, d.Voice, d.ClientID = domain.NonNil(m.Attachments), m.Voice, domain.StrPtr(m.ClientID)
			d.Mentions, _ = cleanMentions(m.Mentions)
			d.ReplyTo, d.Quotes = q.reply, q.quotes
		}
		it.Kind, it.Author, it.Data = domain.KindUserMessage, threads.UserAuthor(), domain.MustJSON(d)
	} else {
		it.Kind, it.Author = domain.KindBotMessage, threads.BotAuthor(from)
		it.Data = domain.MustJSON(domain.BotMessageData{FromBotID: from.ID, ToBotID: t.WorkerID, Direction: "in"})
	}
	if err := e.Writer.Create(ctx, &it); err != nil {
		e.Log.Error("engine: task message", "err", err)
	}
	return it
}

// dispatchTasks starts queued tasks while there are free places. A task that
// waits for the user does not take one.
func (e *Engine) dispatchTasks() {
	e.mu.Lock()
	ctx := e.ctx
	e.mu.Unlock()
	if ctx == nil || ctx.Err() != nil {
		return
	}
	e.tasks.mu.Lock()
	defer e.tasks.mu.Unlock()
	open, err := e.Store.Tasks(ctx, store.TaskFilter{States: openTaskStates, OldestFirst: true})
	if err != nil {
		e.Log.Error("engine: list tasks", "err", err)
		return
	}
	total, per := 0, map[string]int{}
	for _, t := range open {
		if t.State == domain.TaskRunning && e.decorateTask(t).State == domain.TaskRunning {
			total++
			per[t.OwnerID]++
		}
	}
	for _, t := range open {
		if t.State != domain.TaskQueued {
			continue
		}
		if total >= e.cfg.TasksRunning {
			return
		}
		if per[t.OwnerID] >= e.cfg.TasksPerBot {
			continue
		}
		total++
		per[t.OwnerID]++
		e.startLocked(ctx, t)
	}
}

func (e *Engine) startLocked(ctx context.Context, t domain.Task) {
	again := t.StartedAt != nil
	now := e.cfg.Now()
	t.State, t.UpdatedAt = domain.TaskRunning, now
	if !again {
		t.StartedAt = &now
	}
	if err := e.Store.UpdateTask(ctx, t); err != nil {
		e.Log.Error("engine: start task", "task", t.ID, "err", err)
		return
	}
	retry := false
	var late *input
	e.tasks.with(t.ID, func(l *taskLive) { retry, late, l.stopBy = l.retry, l.late, ""; l.retry, l.late = false, nil })
	if t.Kind == domain.TaskCommand {
		e.startCommand(ctx, t)
		e.publishTask(t)
		return
	}
	in := e.taskInput(ctx, t, again, retry, late)
	e.actorFor(taskKey(t.WorkerID, t.ID)).enqueue(in)
	e.publishTask(t)
}

// taskInput is the next turn of a task: everything that waits in its thread
// as one input, or a note to go on.
func (e *Engine) taskInput(ctx context.Context, t domain.Task, again, retry bool, late *input) *input {
	in := &input{kind: triggerTask, taskPrompt: t.Prompt}
	items, _ := e.Store.ItemsByKind(ctx, t.ThreadID, []string{domain.KindUserMessage, domain.KindBotMessage}, 0, 200)
	var parts []string
	thread := domain.Bot{ID: t.WorkerID, ThreadID: t.ThreadID}
	for _, it := range items {
		if it.Status != domain.ItemQueued {
			continue
		}
		q, ok := inputFromItem(ctx, e.Store, it)
		if !ok {
			continue
		}
		if in.itemID == "" {
			in.itemID, in.seq = it.ID, it.Seq
		} else {
			it.Status = domain.ItemDone
			_ = e.Writer.Update(ctx, &it)
		}
		parts = append(parts, e.replyLine(ctx, thread, q.replyTo)+e.quoteLines(ctx, thread, q.quotes)+q.text)
		in.attachments = append(in.attachments, q.attachments...)
		in.mentions = append(in.mentions, q.mentions...)
	}
	if late != nil {
		parts = append([]string{late.text}, parts...)
		in.attachments = append(in.attachments, late.attachments...)
	}
	switch {
	case len(parts) > 0:
		in.text = strings.Join(parts, "\n\nAdded before you started:\n")
		in.taskFollowUp = again
	case retry:
		in.text = "The user wants you to try this task again. Look at what is done already, fix what went wrong and finish it."
		in.taskFollowUp = true
	default:
		in.text = "The Acorn server restarted while you worked on this task. Check what is done already (files, results), then go on and finish it. Do not repeat steps that must not happen twice."
		in.taskFollowUp = true
	}
	return in
}

// --- while it runs ---

// taskBot is the worker as it acts in a task: its thread is the task's.
func (e *Engine) taskBot(ctx context.Context, bot domain.Bot, taskID string) (domain.Bot, error) {
	t, err := e.Store.Task(ctx, taskID)
	if err != nil {
		return bot, err
	}
	bot.ThreadID = t.ThreadID
	if t.Brain != nil {
		bot.Brain = *t.Brain
	}
	return bot, nil
}

// taskStep notes what a task does now.
func (e *Engine) taskStep(taskID, activity string, isNew bool) {
	e.tasks.with(taskID, func(l *taskLive) {
		if activity = oneLine(activity); activity != "" {
			l.activity = domain.Truncate(activity, 160)
		}
		if isNew {
			l.steps++
		}
	})
	e.taskChanged(taskID)
}

const taskPubEvery = 500 * time.Millisecond

// taskChanged tells the clients that something live changed, at most twice a
// second for one task.
func (e *Engine) taskChanged(taskID string) {
	wait := time.Duration(-1)
	e.tasks.with(taskID, func(l *taskLive) {
		if l.pubTimer {
			return
		}
		if wait = taskPubEvery - time.Since(l.lastPub); wait < 0 {
			wait = 0
		}
		l.pubTimer = true
	})
	if wait < 0 {
		return
	}
	time.AfterFunc(wait, func() {
		if _, ok := e.tasks.peek(taskID); !ok {
			return // it ended; its final state is out already
		}
		e.tasks.with(taskID, func(l *taskLive) { l.pubTimer, l.lastPub = false, time.Now() })
		if t, err := e.Store.Task(context.Background(), taskID); err == nil && !t.Ended() {
			e.publishTask(t)
		} else {
			e.tasks.drop(taskID)
		}
	})
}

// taskApproval notes that a task waits for the user, or no longer does.
func (e *Engine) taskApproval(taskID string, r domain.ApprovalRequest) {
	e.tasks.with(taskID, func(l *taskLive) {
		if r.State == domain.ApprovalPending {
			l.approval = r.ID
		} else if l.approval == r.ID {
			l.approval = ""
		}
	})
	e.taskChanged(taskID)
	go e.dispatchTasks() // a waiting task leaves its place to the next one
}

// taskTurnEnded is called by the task's actor after each turn.
func (e *Engine) taskTurnEnded(a *actor, out turnOutcome) {
	if a.ctx.Err() != nil && (out.err != nil || out.cancelled || !out.ran) {
		return // the server stops, or the bot was deleted: not the task's end
	}
	ctx := context.WithoutCancel(a.ctx)
	e.tasks.mu.Lock()
	defer e.tasks.mu.Unlock()
	t, err := e.Store.Task(ctx, a.taskID)
	if err != nil || t.State != domain.TaskRunning {
		return
	}
	live, _ := e.tasks.peek(t.ID)
	a.mu.Lock()
	more := len(a.queue) > 0
	if more && a.queue[0].steering && live.stopBy == "" {
		a.heldEnd = &out
	}
	a.mu.Unlock()
	switch {
	case live.stopBy != "":
		t.State, t.StoppedBy = domain.TaskStopped, live.stopBy
	case more:
		return // a message came in: it goes on with that
	case out.err != nil:
		t.State, t.Error = domain.TaskFailed, domain.Ptr(humanError(out.err))
	case out.cancelled:
		t.State, t.StoppedBy = domain.TaskStopped, "user"
	default:
		t.State = domain.TaskDone
	}
	if s := strings.TrimSpace(out.final); s != "" {
		t.Result = domain.Ptr(domain.Truncate(s, maxTaskResult))
	}
	e.endLocked(ctx, t)
}

// endLocked stores a final state and wakes the owner when it is time.
func (e *Engine) endLocked(ctx context.Context, t domain.Task) {
	now := e.cfg.Now()
	if l, ok := e.tasks.peek(t.ID); ok {
		t.Steps += l.steps
		if l.activity != "" {
			t.Activity = l.activity
		}
	}
	t.FinishedAt, t.UpdatedAt = &now, now
	if t.State == domain.TaskStopped && t.StoppedBy == "bot" {
		t.DeliveredAt = &now // the owner did it itself
	}
	if err := e.Store.UpdateTask(ctx, t); err != nil {
		e.Log.Error("engine: end task", "task", t.ID, "err", err)
	}
	e.tasks.drop(t.ID)
	e.cancelTaskItems(ctx, t)
	e.mu.Lock()
	stopping := e.ctx == nil || e.ctx.Err() != nil
	e.mu.Unlock()
	if stopping {
		return // it ended just before the server stopped: restoreTasks wakes the owner
	}
	e.publishTask(t)
	e.wakeLocked(ctx, t)
	go func() {
		e.retireTask(t)
		e.dispatchTasks()
	}()
}

// cancelTaskItems ends messages no turn will take any more.
func (e *Engine) cancelTaskItems(ctx context.Context, t domain.Task) {
	items, _ := e.Store.ItemsByKind(ctx, t.ThreadID, []string{domain.KindUserMessage, domain.KindBotMessage}, 0, 200)
	for _, it := range items {
		if it.Status == domain.ItemQueued {
			it.Status = domain.ItemCancelled
			_ = e.Writer.Update(ctx, &it)
		}
	}
}

// retireTask closes the agent process of a task that ended. Its session is
// kept, so a later message goes on where it stopped.
func (e *Engine) retireTask(t domain.Task) {
	key := taskKey(t.WorkerID, t.ID)
	e.tasks.mu.Lock()
	cur, err := e.Store.Task(context.Background(), t.ID)
	if err == nil && !cur.Ended() {
		e.tasks.mu.Unlock()
		return // it was started again
	}
	e.mu.Lock()
	a := e.actors[key]
	delete(e.actors, key)
	e.mu.Unlock()
	e.tasks.mu.Unlock()
	if a != nil {
		a.stop()
	}
}

// --- results ---

// wakeLocked queues the turn in which the owner reads the results, when the
// batch of t is ready for it.
func (e *Engine) wakeLocked(ctx context.Context, t domain.Task) {
	if t.Report == domain.ReportUser {
		e.notifyTask(ctx, t)
		return
	}
	batch, err := e.Store.Tasks(ctx, store.TaskFilter{BatchID: t.BatchID, OldestFirst: true})
	if err != nil {
		return
	}
	allEnded, waiting, news := true, 0, false
	for _, x := range batch {
		if !x.Ended() {
			allEnded = false
			continue
		}
		if x.DeliveredAt == nil {
			waiting++
			news = news || x.State != domain.TaskStopped
		}
	}
	if waiting == 0 && !(allEnded && t.Origin.Owes() && e.owesLocked(ctx, t.Origin.ID)) {
		return
	}
	if !allEnded && t.Report != domain.ReportEach {
		return
	}
	if !news && !(allEnded && t.Origin.OwesOther()) {
		return // everything was stopped by the user: they know
	}
	e.queueWake(ctx, t, batch)
}

// owesLocked reports whether tasks of an origin have undelivered results.
func (e *Engine) owesLocked(ctx context.Context, originID string) bool {
	if originID == "" {
		return false
	}
	ts, err := e.Store.Tasks(ctx, store.TaskFilter{OriginID: originID, Undelivered: true, Limit: 1})
	return err == nil && len(ts) > 0
}

func (e *Engine) queueWake(ctx context.Context, t domain.Task, batch []domain.Task) {
	owner, err := e.Store.Bot(ctx, t.OwnerID)
	if err != nil {
		return
	}
	group := domain.Deref(t.GroupID)
	thread := owner.ThreadID
	if group != "" {
		g, err := e.Store.Group(ctx, group)
		if err != nil || !isMember(g, owner.ID) {
			return
		}
		thread = g.ThreadID
	}
	var fresh []domain.Task
	for _, x := range batch {
		if x.Ended() && x.DeliveredAt == nil {
			fresh = append(fresh, x)
		}
	}
	var routine *domain.Routine
	if t.Origin.RunID != "" {
		if r, err := e.Store.Routine(ctx, t.Origin.RoutineID); err == nil {
			routine = &r
		}
	}
	d := resultsData(t.BatchID, t.Origin, routine, fresh)
	it := domain.Item{ThreadID: thread, Kind: domain.KindTaskResults, Author: threads.SystemAuthor(), Status: domain.ItemQueued,
		Text: domain.Ptr(resultsLine(d)), Data: domain.MustJSON(d)}
	if err := e.Writer.Create(ctx, &it); err != nil {
		e.Log.Error("engine: wake after tasks", "err", err)
		return
	}
	in := &input{kind: triggerTaskResults, itemID: it.ID, seq: it.Seq, batchID: t.BatchID, origin: t.Origin, groupID: group,
		hops: t.Origin.Hops, source: t.Origin.Source}
	if o := t.Origin; o.RunID != "" {
		in.runID, in.runTrigger, in.routine = o.RunID, o.RunTrigger, routine
	}
	if o := t.Origin; o.FromBotID != "" {
		in.fromBotID, in.expectsReply, in.replyToItemID = o.FromBotID, true, o.ReplyToItemID
	}
	if c, ok := e.wakesAgain.LoadAndDelete(t.BatchID); ok {
		in.again = c.(*continuation)
	}
	if group != "" {
		e.groupRunnerFor(group).enqueue(&groupMsg{itemID: it.ID, seq: it.Seq, botID: owner.ID, direct: in})
		return
	}
	if t.Origin.Beside {
		// The run goes on in a session of its own; the chat stays free.
		e.actorFor(besideKey(owner.ID, t.Origin.RoutineID)).enqueue(in)
		return
	}
	e.actorFor(owner.ID).enqueue(in)
}

// resultsData counts the results a turn reads.
func resultsData(batchID string, o domain.TaskOrigin, r *domain.Routine, ts []domain.Task) domain.TaskResultsData {
	d := domain.TaskResultsData{BatchID: batchID, TaskIDs: []string{}, Source: o.Source}
	if r != nil {
		d.Routine = &domain.TaskRoutine{ID: r.ID, Name: r.Name, RunID: o.RunID, Beside: o.Beside}
	}
	for _, x := range ts {
		d.TaskIDs = append(d.TaskIDs, x.ID)
		switch x.State {
		case domain.TaskDone:
			d.Done++
		case domain.TaskFailed:
			d.Failed++
		default:
			d.Stopped++
		}
	}
	return d
}

func resultsLine(d domain.TaskResultsData) string {
	var parts []string
	add := func(n int, what string) {
		if n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n, what))
		}
	}
	add(d.Done, "done")
	add(d.Failed, "failed")
	add(d.Stopped, "stopped")
	return "Background tasks: " + strings.Join(parts, ", ")
}

// notifyTask tells the user that a task they started has ended.
func (e *Engine) notifyTask(ctx context.Context, t domain.Task) {
	if e.Notify == nil || t.State == domain.TaskStopped {
		return
	}
	title, body := t.Title, domain.Deref(t.Result)
	if t.State == domain.TaskFailed {
		title, body = title+" failed", domain.Deref(t.Error)
	}
	if body == "" {
		body = "Finished."
	}
	_, _ = e.Notify.Notify(ctx, t.OwnerID, title, domain.Truncate(body, 500), domain.StrPtr(t.CardItemID))
}

// collectResults returns the results a wake-up brings: those of its batch,
// and of other batches of the same chat that are ready and owe nobody else
// an answer (their own wake-up then has nothing left to do).
func (e *Engine) collectResults(ctx context.Context, bot domain.Bot, in *input) []domain.Task {
	e.tasks.mu.Lock()
	defer e.tasks.mu.Unlock()
	ts, err := e.Store.Tasks(ctx, store.TaskFilter{OwnerID: bot.ID, Undelivered: true, OldestFirst: true})
	if err != nil {
		return nil
	}
	busy := map[string]bool{}
	for _, t := range ts {
		if !t.Ended() && t.Report == domain.ReportAll {
			busy[t.BatchID] = true
		}
	}
	var out []domain.Task
	for _, t := range ts {
		if !t.Ended() || t.Report == domain.ReportUser || domain.Deref(t.GroupID) != in.groupID {
			continue
		}
		if t.BatchID == in.batchID || (!busy[t.BatchID] && !t.Origin.Owes() && !in.origin.Beside) {
			out = append(out, t)
		}
	}
	return out
}

func (e *Engine) markDelivered(ctx context.Context, ts []domain.Task) {
	if len(ts) == 0 {
		return
	}
	e.tasks.mu.Lock()
	defer e.tasks.mu.Unlock()
	now := e.cfg.Now()
	for _, t := range ts {
		// Read it again: it may have been started again meanwhile.
		if cur, err := e.Store.Task(ctx, t.ID); err == nil && cur.Ended() && cur.DeliveredAt == nil {
			cur.DeliveredAt = &now
			_ = e.Store.UpdateTask(ctx, cur)
		}
	}
}

// openWork reports whether the turn of in left tasks that will wake the bot
// again. What the turn owes (a routine's report, an answer to a bot) then
// waits for that turn.
func (e *Engine) openWork(ctx context.Context, in *input, turnID string) bool {
	o := originOf(in, turnID)
	if o.ID == "" || !o.Owes() {
		return false
	}
	e.tasks.mu.Lock()
	defer e.tasks.mu.Unlock()
	return e.owesLocked(ctx, o.ID)
}

// ReadTask returns a task to its owner. Reading a final result counts as
// delivered, unless another turn still has to answer somebody with it.
func (e *Engine) ReadTask(ctx context.Context, botID, groupID, id string) (domain.Task, error) {
	t, err := e.ownTask(ctx, botID, id)
	if err != nil {
		return t, err
	}
	if t.Ended() && t.DeliveredAt == nil {
		same := !t.Origin.Owes()
		if a := e.existingActor(CallerKey(ctx, botID, groupID, "")); a != nil && !same {
			same = originOf(a.currentInput(), a.currentTurnID()).ID == t.Origin.ID
		}
		if same {
			e.markDelivered(ctx, []domain.Task{t})
		}
	}
	if e.Approvals != nil {
		e.Approvals.PassMarks(ctx, taskKey(t.WorkerID, t.ID), CallerKey(ctx, botID, groupID, ""), botID)
	}
	return e.decorateTask(t), nil
}

func (e *Engine) ownTask(ctx context.Context, botID, id string) (domain.Task, error) {
	t, err := e.Store.Task(ctx, strings.TrimSpace(id))
	if err != nil || t.OwnerID != botID {
		return t, badTask("there is no task %q of yours; task_list shows them", id)
	}
	return t, nil
}

// --- changing ---

// MessageTask gives a task a new direction, or more work after it ended.
// botID is the owner that writes; "" means the user.
func (e *Engine) MessageTask(ctx context.Context, botID, id string, m MessageInput) (domain.Item, error) {
	var from domain.Bot
	var err error
	if botID != "" {
		if _, err = e.ownTask(ctx, botID, id); err != nil {
			return domain.Item{}, err
		}
		if from, err = e.Store.Bot(ctx, botID); err != nil {
			return domain.Item{}, err
		}
	}
	if m.Empty() {
		return domain.Item{}, badTask("the message is empty")
	}
	bg := context.WithoutCancel(ctx)
	e.tasks.mu.Lock()
	t, err := e.Store.Task(ctx, id)
	if err == nil {
		// An app that got no answer sends again: the message counts once.
		if it, ok := e.sentBefore(ctx, t.ThreadID, m.ClientID); ok {
			e.tasks.mu.Unlock()
			return it, nil
		}
	}
	if err == nil && t.Kind == domain.TaskCommand {
		err = badTask("this task is a command and cannot read messages; stop it or start another task")
	}
	if err == nil && t.Ended() {
		err = e.workerThere(ctx, t)
	}
	if err != nil {
		e.tasks.mu.Unlock()
		return domain.Item{}, err
	}
	quoted, err := e.taskQuotes(ctx, t, m)
	if err != nil {
		e.tasks.mu.Unlock()
		return domain.Item{}, err
	}
	it := e.writeTaskMessage(bg, t, from, m.Text, &m, botID == "", quoted)
	key := taskKey(t.WorkerID, t.ID)
	if botID != "" && e.Approvals != nil {
		e.Approvals.PassMarks(bg, CallerKey(ctx, botID, "", ""), key, t.WorkerID)
	}
	running := t.State == domain.TaskRunning
	switch {
	case running:
		if in, ok := inputFromItem(bg, e.Store, it); ok {
			in.kind, in.taskFollowUp, in.taskPrompt, in.taskFrom = triggerUser, true, t.Prompt, botID
			e.actorFor(key).enqueue(in)
		}
	case t.Ended():
		e.reopenLocked(bg, &t, botID == "")
	}
	e.tasks.mu.Unlock()
	if !running {
		e.dispatchTasks()
		return it, nil
	}
	// The brain reads it now if it can; otherwise its turn is stopped and
	// goes on with the message. The session keeps what was done.
	if out, _, err := e.SteerQueued(bg, key, it.ID); err == nil {
		return out, nil
	}
	_, _ = e.SendQueuedNow(bg, key, it.ID)
	if cur, err := e.Store.Item(ctx, it.ID); err == nil {
		it = cur
	}
	return it, nil
}

func (e *Engine) workerThere(ctx context.Context, t domain.Task) error {
	if _, err := e.Store.Bot(ctx, t.WorkerID); err != nil {
		return badTask("the bot that did this task was deleted")
	}
	return nil
}

// reopenLocked queues a task that had ended. When the user did it, they read
// the answer in the task; the bot is not woken for it.
func (e *Engine) reopenLocked(ctx context.Context, t *domain.Task, byUser bool) {
	t.State, t.Error, t.ExitCode, t.StoppedBy = domain.TaskQueued, nil, nil, ""
	t.FinishedAt, t.DeliveredAt = nil, nil
	if byUser {
		t.Report = domain.ReportUser
	} else {
		t.Report = domain.ReportEach
	}
	t.UpdatedAt = e.cfg.Now()
	if err := e.Store.UpdateTask(ctx, *t); err != nil {
		e.Log.Error("engine: start task again", "task", t.ID, "err", err)
	}
	e.publishTask(*t)
}

// reopenForOwnerLocked queues a task again on the user's word. A bot that
// asked for the result gets the new one.
func (e *Engine) reopenForOwnerLocked(ctx context.Context, t *domain.Task) {
	report := t.Report
	e.reopenLocked(ctx, t, true)
	if t.StartedBy == "bot" && report != domain.ReportUser {
		t.Report = domain.ReportEach
		_ = e.Store.UpdateTask(ctx, *t)
	}
}

// RetryTask starts a task that ended once more (the user pressed Try again).
func (e *Engine) RetryTask(ctx context.Context, id string) (domain.Task, error) {
	e.tasks.mu.Lock()
	t, err := e.Store.Task(ctx, id)
	if err == nil && !t.Ended() {
		err = badTask("this task is still running")
	}
	if err == nil {
		err = e.workerThere(ctx, t)
	}
	if err != nil {
		e.tasks.mu.Unlock()
		return t, err
	}
	e.reopenForOwnerLocked(context.WithoutCancel(ctx), &t)
	e.tasks.with(t.ID, func(l *taskLive) { l.retry = true })
	e.tasks.mu.Unlock()
	e.dispatchTasks()
	return e.Task(ctx, id)
}

// StopTask stops a task; by is "user" or "bot". It returns at once; the
// task ends when its agent has let go (a few seconds at most).
func (e *Engine) StopTask(ctx context.Context, id, by string) (domain.Task, error) {
	bg := context.WithoutCancel(ctx)
	e.tasks.mu.Lock()
	t, err := e.Store.Task(ctx, id)
	if err != nil || t.Ended() {
		e.tasks.mu.Unlock()
		return t, err
	}
	var cancel context.CancelFunc
	if t.State == domain.TaskRunning {
		e.tasks.with(id, func(l *taskLive) { l.stopBy, cancel = by, l.cancel })
	}
	a := e.existingActor(taskKey(t.WorkerID, t.ID))
	idle := cancel == nil && (a == nil || (a.currentTurnID() == "" && !a.hasQueue()))
	if t.State == domain.TaskQueued || idle {
		t.State, t.StoppedBy = domain.TaskStopped, by
		e.endLocked(bg, t)
		e.tasks.mu.Unlock()
		return e.Task(ctx, id)
	}
	e.tasks.mu.Unlock()
	if cancel != nil {
		cancel()
	} else {
		go e.cancelTaskTurn(a)
	}
	return e.Task(ctx, id)
}

// cancelTaskTurn stops the turn of a task. The turn may be about to start,
// so it tries for a moment.
func (e *Engine) cancelTaskTurn(a *actor) {
	for i := 0; i < 200 && a.ctx.Err() == nil; i++ {
		if a.cancelTurn() {
			return
		}
		if t, err := e.Store.Task(a.ctx, a.taskID); err != nil || t.Ended() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func (a *actor) hasQueue() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.queue) > 0
}

// StopTasks stops every open task that the filter selects.
func (e *Engine) StopTasks(ctx context.Context, f store.TaskFilter, by string) (int, error) {
	f.States, f.Limit = openTaskStates, 0
	ts, err := e.Store.Tasks(ctx, f)
	if err != nil {
		return 0, err
	}
	// Queued ones first, so that stopping one does not start the next.
	n := 0
	for _, state := range openTaskStates {
		for _, t := range ts {
			if t.State != state {
				continue
			}
			if _, err := e.StopTask(ctx, t.ID, by); err == nil {
				n++
			}
		}
	}
	return n, nil
}

// DeleteTask stops a task and removes it with its thread.
func (e *Engine) DeleteTask(ctx context.Context, id string) error {
	t, err := e.Store.Task(ctx, id)
	if err != nil {
		return err
	}
	if !t.Ended() {
		if _, err := e.StopTask(ctx, id, "user"); err != nil {
			return err
		}
	}
	e.stopActor(taskKey(t.WorkerID, t.ID))
	bg := context.WithoutCancel(ctx)
	if e.Approvals != nil {
		e.Approvals.CancelPendingInThread(bg, t.ThreadID)
	}
	e.tasks.mu.Lock()
	err = e.Store.DeleteTask(bg, t)
	e.tasks.drop(id)
	e.tasks.mu.Unlock()
	if err != nil {
		return err
	}
	e.Bus.Publish(events.TypeTaskDeleted, map[string]string{"id": id})
	return nil
}

// stopRunTasks stops the tasks of a routine run the user stopped. The run
// ends with that, so nobody is woken. It reports whether there were any.
func (e *Engine) stopRunTasks(ctx context.Context, botID, runID string) bool {
	ts, err := e.Store.Tasks(ctx, store.TaskFilter{OwnerID: botID, Undelivered: true})
	if err != nil {
		return false
	}
	found := false
	now := e.cfg.Now()
	for _, t := range ts {
		if t.Origin.RunID != runID {
			continue
		}
		found = true
		e.tasks.mu.Lock()
		if cur, err := e.Store.Task(ctx, t.ID); err == nil {
			cur.DeliveredAt = &now
			_ = e.Store.UpdateTask(ctx, cur)
		}
		e.tasks.mu.Unlock()
		if !t.Ended() {
			_, _ = e.StopTask(ctx, t.ID, "user")
		}
	}
	return found
}

func (e *Engine) finishStoppedRun(ctx context.Context, runID string) {
	if e.Routines != nil {
		e.Routines.FinishRun(ctx, runID, routines.RunResult{Cancelled: true, Reason: "Stopped while its background tasks ran."})
	}
}

// dropWake hides a wake-up that has nothing to bring any more.
func (e *Engine) dropWake(ctx context.Context, in *input) {
	if it, err := e.Store.Item(ctx, in.itemID); err == nil {
		it.Status = domain.ItemCancelled
		_ = e.Writer.Update(ctx, &it)
	}
}

// tasksOfDeletedBot ends the tasks a deleted bot started or worked on. Its
// actors are gone already.
func (e *Engine) tasksOfDeletedBot(ctx context.Context, botID string) {
	ts, err := e.Store.Tasks(ctx, store.TaskFilter{BotID: botID, States: openTaskStates})
	if err != nil {
		return
	}
	for _, t := range ts {
		if t.OwnerID == botID && t.WorkerID != botID {
			_, _ = e.StopTask(ctx, t.ID, "user")
			continue
		}
		var cancel context.CancelFunc
		e.tasks.with(t.ID, func(l *taskLive) { cancel = l.cancel })
		if cancel != nil {
			cancel()
		}
		e.tasks.mu.Lock()
		if cur, err := e.Store.Task(ctx, t.ID); err == nil && !cur.Ended() {
			cur.State, cur.Error = domain.TaskFailed, domain.Ptr("The bot that worked on it was deleted.")
			e.endLocked(ctx, cur)
		}
		e.tasks.mu.Unlock()
	}
}

// --- restart ---

// waitedForUser reports whether a task stood at a request for approval when
// the server stopped: the request is the last thing in its thread.
func (e *Engine) waitedForUser(ctx context.Context, t domain.Task) bool {
	items, err := e.Store.ItemsByKind(ctx, t.ThreadID, []string{domain.KindApproval, domain.KindToolCall, domain.KindAssistantMessage}, 0, 1)
	return err == nil && len(items) == 1 && items[0].Kind == domain.KindApproval && items[0].Status == domain.ItemCancelled
}

// restoreTasks goes on with the tasks of the last run of the server. A task
// that waited for the user did nothing when the server stopped: the restart
// does not count against it, and a command there never started and asks again.
func (e *Engine) restoreTasks(ctx context.Context) error {
	// Wake-ups that waited are made again from the tasks.
	if old, err := e.Store.ItemsWithStatus(ctx, domain.KindTaskResults, domain.ItemQueued); err == nil {
		for _, it := range old {
			it.Status = domain.ItemCancelled
			_ = e.Writer.Update(ctx, &it)
		}
	}
	running, err := e.Store.Tasks(ctx, store.TaskFilter{States: []string{domain.TaskRunning}, OldestFirst: true})
	if err != nil {
		return err
	}
	e.tasks.mu.Lock()
	for _, t := range running {
		t.UpdatedAt = e.cfg.Now()
		waited := e.waitedForUser(ctx, t)
		if !waited {
			t.Resumes++
		}
		switch {
		case t.Kind == domain.TaskCommand && waited:
			t.State, t.StartedAt = domain.TaskQueued, nil
		case t.Kind == domain.TaskCommand:
			t.State, t.Error = domain.TaskFailed, domain.Ptr("The Acorn server restarted while the command ran, which ended it.")
		case t.Resumes > maxTaskResumes:
			t.State, t.Error = domain.TaskFailed, domain.Ptr("The Acorn server restarted several times while this task ran, so it was given up.")
		default:
			t.State = domain.TaskQueued
		}
		if t.Ended() {
			now := e.cfg.Now()
			t.FinishedAt = &now
		}
		if err := e.Store.UpdateTask(ctx, t); err != nil {
			e.tasks.mu.Unlock()
			return err
		}
	}
	ended, err := e.Store.Tasks(ctx, store.TaskFilter{States: endedTaskStates, Undelivered: true, OldestFirst: true})
	if err == nil {
		seen := map[string]bool{}
		for _, t := range ended {
			if t.Report != domain.ReportUser && !seen[t.BatchID] {
				seen[t.BatchID] = true
				e.wakeLocked(ctx, t)
			}
		}
	}
	e.tasks.mu.Unlock()
	e.dispatchTasks()
	return err
}

// CallTask returns the task a tool call came from, checked against the bot.
func (e *Engine) CallTask(ctx context.Context, botID, taskID string) (domain.Task, bool) {
	if taskID == "" {
		return domain.Task{}, false
	}
	t, err := e.Store.Task(ctx, taskID)
	return t, err == nil && t.WorkerID == botID
}

// shortTitle names a task by the first words of what it was asked.
func shortTitle(prompt string) string {
	words := strings.Fields(prompt)
	if len(words) <= 8 {
		return strings.Join(words, " ")
	}
	return strings.TrimRight(strings.Join(words[:8], " "), ".,;:") + "…"
}
