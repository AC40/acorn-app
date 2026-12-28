package engine

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"

	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/features"
	"acorn/internal/routines"
	"acorn/internal/store"
	"acorn/internal/threads"
)

const tasksPerBot = 4

const (
	maxTaskResult  = 16 << 10
	maxTaskResumes = 3
	maxResultChars = 8000
)

var ErrBadTask = errors.New("invalid task")

func badTask(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrBadTask, fmt.Sprintf(format, a...))
}

type TaskStart struct {
	OwnerID string
	GroupID string
	Specs   []domain.TaskSpec
	Report  domain.TaskReport
	ByUser  bool
	Message *MessageInput
}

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
		if !g.Has(owner.ID) {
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
	var origin domain.TaskOrigin
	turnID := ""
	if !req.ByUser {
		origin, turnID = e.originOfCall(ctx, owner.ID, req.GroupID)
	}
	now := e.cfg.Now()
	base := domain.Task{BatchID: domain.NewID(), CardItemID: domain.NewID(), OwnerID: owner.ID, GroupID: domain.StrPtr(req.GroupID),
		StartedBy: by, Report: report, State: domain.TaskQueued, CreatedAt: now, UpdatedAt: now, Origin: origin}
	ts := make([]domain.Task, len(req.Specs))
	for i, sp := range req.Specs {
		if ts[i], err = e.taskOf(ctx, owner, base, sp, i+1); err != nil {
			return nil, err
		}
	}
	bg := context.WithoutCancel(ctx)
	if err := e.storeTasks(bg, owner, req, ts); err != nil {
		return nil, err
	}

	ids := make([]string, len(ts))
	titles := make([]string, len(ts))
	for i, t := range ts {
		ids[i], titles[i] = t.ID, t.Title
	}
	author := threads.BotAuthor(owner)
	if req.ByUser {
		author = threads.UserAuthor()
	}
	it := domain.Item{ID: base.CardItemID, ThreadID: chatThread, TurnID: domain.StrPtr(turnID), Kind: domain.KindTasks, Author: author,
		Status: domain.ItemDone, Text: domain.Ptr(strings.Join(titles, "\n")),
		Data: domain.MustJSON(domain.TasksData{BatchID: base.BatchID, TaskIDs: ids, StartedBy: by})}
	if err := e.Writer.Create(bg, &it); err != nil {
		e.Log.Error("engine: task card", "err", err)
	}
	for _, t := range ts {
		e.publishTask(t)
	}
	from := callerSession(ctx, owner.ID, req.GroupID)
	for _, t := range ts {
		if !req.ByUser || t.WithChat {
			e.Approvals.PassMarks(bg, from, domain.TaskSession(t.WorkerID, t.ID), t.WorkerID)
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

func (e *Engine) taskOf(ctx context.Context, owner domain.Bot, t domain.Task, sp domain.TaskSpec, n int) (domain.Task, error) {
	var none domain.Task
	byUser := t.StartedBy == "user"
	t.ID, t.ThreadID = domain.NewID(), domain.NewID()
	worker := owner
	if h := strings.TrimPrefix(strings.TrimSpace(sp.Bot), "@"); h != "" {
		var err error
		if worker, err = e.Store.Bot(ctx, h); err != nil {
			return none, badTask("task %d: there is no bot @%s", n, h)
		}
		if worker.ID != owner.ID && !byUser && !owner.Permissions.MessageBots {
			return none, badTask("task %d: you may not give work to other bots", n)
		}
	}
	t.WorkerID = worker.ID
	prompt, cmd := strings.TrimSpace(sp.Prompt), strings.TrimSpace(sp.Command)
	switch {
	case prompt != "" && cmd != "":
		return none, badTask("task %d: give a prompt or a command, not both", n)
	case prompt == "" && cmd == "":
		return none, badTask("task %d has no prompt", n)
	case cmd != "":
		if !worker.Permissions.Shell {
			return none, badTask("task %d: @%s may not use the shell", n, worker.Handle)
		}
		if worker.ID != owner.ID {
			return none, badTask("task %d: a command runs on your own computer; give another bot a prompt instead", n)
		}
		if sp.TimeoutMinutes < 0 || sp.TimeoutMinutes > 24*60 {
			return none, badTask("task %d: timeoutMinutes must be between 1 and 1440", n)
		}
		t.Kind, t.Prompt, t.TimeoutMinutes = domain.TaskCommand, cmd, cmp.Or(sp.TimeoutMinutes, 120)
	default:
		t.Kind, t.Prompt = domain.TaskAgent, prompt
		switch sp.Context {
		case "", "none":
		case "chat":
			t.WithChat = true
		default:
			return none, badTask("task %d: context must be chat, none or left out", n)
		}
		if sp.Brain != nil {
			if err := sp.Brain.Check(); err != nil {
				return none, badTask("task %d: %v", n, err)
			}
			if !e.CanRun(*sp.Brain) {
				return none, badTask("task %d: no installed brain can run %s", n, BrainLabel(*sp.Brain))
			}
		}
		t.Brain = sp.Brain
	}
	t.Title = domain.Truncate(oneLine(cmp.Or(strings.TrimSpace(sp.Title), shortTitle(t.Prompt))), 90)
	return t, nil
}

func (e *Engine) storeTasks(ctx context.Context, owner domain.Bot, req TaskStart, ts []domain.Task) error {
	e.tasks.beforeActorMu.Lock()
	defer e.tasks.beforeActorMu.Unlock()
	open, err := e.Store.Tasks(ctx, store.TaskFilter{OwnerID: owner.ID, States: openTaskStates})
	if err != nil {
		return err
	}
	if len(open)+len(ts) > domain.TaskMaxOpen {
		return badTask("%d tasks are open already and the limit is %d; wait for results or stop some", len(open), domain.TaskMaxOpen)
	}
	return e.createWithPromptsLocked(ctx, owner, req, ts)
}

func (e *Engine) createWithPromptsLocked(ctx context.Context, owner domain.Bot, req TaskStart, ts []domain.Task) error {
	if err := e.Store.CreateTasks(ctx, ts); err != nil {
		return err
	}
	for _, t := range ts {
		if t.Kind != domain.TaskAgent {
			continue
		}
		if _, err := e.writeTaskMessage(ctx, t, owner, t.Prompt, req.Message, req.ByUser, taskQuoted{}); err != nil {
			for _, t := range ts {
				if derr := e.Store.DeleteTask(ctx, t); derr != nil {
					e.Log.Error("engine: take a task back", "task", t.ID, "err", derr)
				}
			}
			return err
		}
	}
	return nil
}

func (e *Engine) originOfCall(ctx context.Context, botID, groupID string) (domain.TaskOrigin, string) {
	a := e.existingActor(callerSession(ctx, botID, groupID))
	if a == nil {
		return domain.TaskOrigin{}, ""
	}
	turnID := a.currentTurnID()
	o := originOf(a.currentInput(), turnID)
	o.Beside = a.RoutineID() != ""
	return o, turnID
}

var openTaskStates = []domain.TaskState{domain.TaskQueued, domain.TaskRunning}
var endedTaskStates = []domain.TaskState{domain.TaskDone, domain.TaskFailed, domain.TaskStopped}

func originOf(in *input, turnID string) domain.TaskOrigin {
	if in == nil {
		return domain.TaskOrigin{}
	}
	if in.kind == domain.TurnByTaskResults {
		return in.origin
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
	if in.source != nil && in.source.Chat() {
		o.Source = in.source
	}
	return o
}

type taskQuoted struct {
	reply  *domain.ReplyRef
	quotes []domain.Quote
}

func (e *Engine) taskQuotes(ctx context.Context, t domain.Task, m MessageInput) (q taskQuoted, err error) {
	in := domain.Bot{ThreadID: t.ThreadID}
	if q.reply, err = e.replyRef(ctx, in, m.ReplyTo, m.ReplyQuote); err == nil {
		q.quotes, err = e.quoteRefs(ctx, in, m.Quotes)
	}
	return q, err
}

func (e *Engine) writeTaskMessage(ctx context.Context, t domain.Task, from domain.Bot, text string, m *MessageInput, byUser bool, q taskQuoted) (domain.Item, error) {
	it := domain.Item{ThreadID: t.ThreadID, Status: domain.ItemQueued, Text: &text}
	if byUser {
		d := domain.UserMessageData{Attachments: []domain.AttachmentRef{}}
		if m != nil {
			d.Attachments, d.Voice, d.ClientID = domain.NonNil(m.Attachments), m.Voice, domain.StrPtr(m.ClientID)
			d.Prepared, d.Others = m.NotTypedByUser, m.WordsOfOthersIn
			d.Mentions, _ = cleanMentions(m.Mentions)
			d.ReplyTo, d.Quotes = q.reply, q.quotes
		}
		it.Kind, it.Author, it.Data = domain.KindUserMessage, threads.UserAuthor(), domain.MustJSON(d)
	} else {
		it.Kind, it.Author = domain.KindBotMessage, threads.BotAuthor(from)
		it.Data = domain.MustJSON(domain.BotMessageData{FromBotID: from.ID, ToBotID: t.WorkerID, Direction: "in"})
	}
	return it, e.Writer.Create(ctx, &it)
}

func (e *Engine) dispatchTasks() {
	ctx := e.ctx
	if ctx.Err() != nil {
		return
	}
	e.tasks.beforeActorMu.Lock()
	defer e.tasks.beforeActorMu.Unlock()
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
		if per[t.OwnerID] >= tasksPerBot {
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
	e.logTaskStart(t, again)
	retry := false
	var late *input
	e.tasks.with(t.ID, func(l *taskLive) { retry, late, l.stopBy = l.retry, l.late, ""; l.retry, l.late = false, nil })
	if t.Kind == domain.TaskCommand {
		e.startCommand(ctx, t)
		e.publishTask(t)
		return
	}
	in, err := e.taskInput(ctx, t, again, retry, late)
	if err != nil {
		t.State, t.Error = domain.TaskFailed, domain.Ptr("What it has to do could not be read: "+err.Error())
		e.endLocked(ctx, t)
		return
	}
	e.actorFor(domain.TaskSession(t.WorkerID, t.ID)).enqueue(in)
	e.publishTask(t)
}

func (e *Engine) taskInput(ctx context.Context, t domain.Task, again, retry bool, late *input) (*input, error) {
	in := &input{kind: domain.TurnByTask, taskPrompt: t.Prompt}
	items, err := e.Store.ItemsByKind(ctx, t.ThreadID, []domain.ItemKind{domain.KindUserMessage, domain.KindBotMessage}, 0, 200)
	if err != nil {
		return nil, err
	}
	var parts []string
	thread := domain.Bot{ID: t.WorkerID, ThreadID: t.ThreadID}
	for _, it := range items {
		if it.Status != domain.ItemQueued {
			continue
		}
		q, ok := inputFromItem(it)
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
		in.others = cmp.Or(in.others, q.others)
	}
	if late != nil {
		parts = append([]string{late.text}, parts...)
		in.attachments = append(in.attachments, late.attachments...)
		in.others = cmp.Or(in.others, late.others)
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
	return in, nil
}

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
	it, session, running, err := e.messageLocked(ctx, from, id, m)
	if err != nil {
		return domain.Item{}, err
	}
	if !running {
		e.dispatchTasks()
		return it, nil
	}
	if out, _, err := e.SteerQueued(bg, session, it.ID); err == nil {
		return out, nil
	}
	_, _ = e.SendQueuedNow(bg, session, it.ID)
	if cur, err := e.Store.Item(ctx, it.ID); err == nil {
		it = cur
	}
	return it, nil
}

func (e *Engine) messageLocked(ctx context.Context, from domain.Bot, id string, m MessageInput) (it domain.Item, session domain.Session, running bool, err error) {
	e.tasks.beforeActorMu.Lock()
	defer e.tasks.beforeActorMu.Unlock()
	var none domain.Session
	t, err := e.Store.Task(ctx, id)
	if err != nil {
		return it, none, false, err
	}
	if it, ok := e.sentBefore(ctx, t.ThreadID, m.ClientID); ok {
		return it, none, false, nil
	}
	if t.Kind == domain.TaskCommand {
		return it, none, false, badTask("this task is a command and cannot read messages; stop it or start another task")
	}
	if t.Ended() {
		if err := e.workerThere(ctx, t); err != nil {
			return it, none, false, err
		}
	}
	quoted, err := e.taskQuotes(ctx, t, m)
	if err != nil {
		return it, none, false, err
	}
	bg := context.WithoutCancel(ctx)
	byUser := from.ID == ""
	if it, err = e.writeTaskMessage(bg, t, from, m.Text, &m, byUser, quoted); err != nil {
		return it, none, false, err
	}
	session = domain.TaskSession(t.WorkerID, t.ID)
	if !byUser {
		e.Approvals.PassMarks(bg, callerSession(ctx, from.ID, ""), session, t.WorkerID)
	}
	if t.State == domain.TaskRunning {
		in, _ := inputFromItem(it)
		in.kind, in.taskFollowUp, in.taskPrompt, in.taskFrom = domain.TurnByUser, true, t.Prompt, from.ID
		e.actorFor(session).enqueue(in)
		return it, session, true, nil
	}
	if t.Ended() {
		report := domain.ReportEach
		if byUser {
			report = domain.ReportUser
		}
		if err := e.reopenLocked(bg, &t, report); err != nil {
			e.cancelTaskItems(bg, t)
			return it, none, false, err
		}
	}
	return it, session, false, nil
}

func (e *Engine) workerThere(ctx context.Context, t domain.Task) error {
	if _, err := e.Store.Bot(ctx, t.WorkerID); err != nil {
		return badTask("the bot that did this task was deleted")
	}
	return nil
}

func (e *Engine) reopenLocked(ctx context.Context, t *domain.Task, report domain.TaskReport) error {
	t.State, t.Error, t.ExitCode, t.StoppedBy = domain.TaskQueued, nil, nil, ""
	t.FinishedAt, t.DeliveredAt = nil, nil
	t.Report, t.UpdatedAt = report, e.cfg.Now()
	if err := e.Store.UpdateTask(ctx, *t); err != nil {
		return err
	}
	e.publishTask(*t)
	return nil
}

func (e *Engine) reopenForOwnerLocked(ctx context.Context, t *domain.Task) error {
	report := domain.ReportUser
	if t.StartedBy == "bot" && t.Report != domain.ReportUser {
		report = domain.ReportEach
	}
	return e.reopenLocked(ctx, t, report)
}

func (e *Engine) RetryTask(ctx context.Context, id string) (domain.Task, error) {
	e.tasks.beforeActorMu.Lock()
	t, err := e.Store.Task(ctx, id)
	if err == nil && !t.Ended() {
		err = badTask("this task is still running")
	}
	if err == nil {
		err = e.workerThere(ctx, t)
	}
	if err == nil {
		err = e.reopenForOwnerLocked(context.WithoutCancel(ctx), &t)
	}
	if err != nil {
		e.tasks.beforeActorMu.Unlock()
		return t, err
	}
	e.tasks.with(t.ID, func(l *taskLive) { l.retry = true })
	e.tasks.beforeActorMu.Unlock()
	e.dispatchTasks()
	return e.Task(ctx, id)
}

func (e *Engine) StopTask(ctx context.Context, id, by string) (domain.Task, error) {
	bg := context.WithoutCancel(ctx)
	e.tasks.beforeActorMu.Lock()
	t, err := e.Store.Task(ctx, id)
	if err != nil || t.Ended() {
		e.tasks.beforeActorMu.Unlock()
		return t, err
	}
	var cancel context.CancelFunc
	if t.State == domain.TaskRunning {
		e.tasks.with(id, func(l *taskLive) { l.stopBy, cancel = by, l.cancel })
	}
	a := e.existingActor(domain.TaskSession(t.WorkerID, t.ID))
	idle := cancel == nil && (a == nil || (a.currentTurnID() == "" && !a.hasQueue()))
	if t.State == domain.TaskQueued || idle {
		t.State, t.StoppedBy = domain.TaskStopped, by
		e.endLocked(bg, t)
		e.tasks.beforeActorMu.Unlock()
		return e.Task(ctx, id)
	}
	e.tasks.beforeActorMu.Unlock()
	if cancel != nil {
		cancel()
	} else {
		a.cancelTurn()
	}
	return e.Task(ctx, id)
}

func (a *actor) hasQueue() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.queue) > 0
}

func (e *Engine) StopTasks(ctx context.Context, f store.TaskFilter, by string) (int, error) {
	f.States, f.Limit = openTaskStates, 0
	ts, err := e.Store.Tasks(ctx, f)
	if err != nil {
		return 0, err
	}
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
	e.StopSession(domain.TaskSession(t.WorkerID, t.ID))
	bg := context.WithoutCancel(ctx)
	e.Approvals.CancelPendingInThread(bg, t.ThreadID)
	e.tasks.beforeActorMu.Lock()
	err = e.Store.DeleteTask(bg, t)
	e.tasks.drop(id)
	e.tasks.beforeActorMu.Unlock()
	if err != nil {
		return err
	}
	e.Bus.Publish(events.TypeTaskDeleted, map[string]string{"id": id})
	return nil
}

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
		e.tasks.beforeActorMu.Lock()
		if cur, err := e.Store.Task(ctx, t.ID); err == nil {
			cur.DeliveredAt = &now
			_ = e.Store.UpdateTask(ctx, cur)
		}
		e.tasks.beforeActorMu.Unlock()
		if !t.Ended() {
			_, _ = e.StopTask(ctx, t.ID, "user")
		}
	}
	return found
}

func (e *Engine) finishStoppedRun(ctx context.Context, runID string) {
	e.Routines.FinishRun(ctx, runID, routines.RunResult{Cancelled: true, Reason: "Stopped while its background tasks ran."})
}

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
		e.tasks.beforeActorMu.Lock()
		if cur, err := e.Store.Task(ctx, t.ID); err == nil && !cur.Ended() {
			cur.State, cur.Error = domain.TaskFailed, domain.Ptr("The bot that worked on it was deleted.")
			e.endLocked(ctx, cur)
		}
		e.tasks.beforeActorMu.Unlock()
	}
}

func (e *Engine) CallTask(ctx context.Context, botID, taskID string) (domain.Task, bool) {
	if taskID == "" {
		return domain.Task{}, false
	}
	t, err := e.Store.Task(ctx, taskID)
	return t, err == nil && t.WorkerID == botID
}

func shortTitle(prompt string) string {
	words := strings.Fields(prompt)
	if len(words) <= 8 {
		return strings.Join(words, " ")
	}
	return strings.TrimRight(strings.Join(words[:8], " "), ".,;:") + "…"
}
