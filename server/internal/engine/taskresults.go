package engine

import (
	"context"
	"fmt"
	"strings"

	"acorn/internal/domain"
	"acorn/internal/store"
	"acorn/internal/threads"
)

// The end of a background task, and how its result reaches the owner.

// taskTurnEnded is called by the task's actor after each turn.
func (e *Engine) taskTurnEnded(a *actor, out turnOutcome) {
	if a.ctx.Err() != nil && out.end != turnCompleted {
		return // the server stops, or the bot was deleted: not the task's end
	}
	ctx := context.WithoutCancel(a.ctx)
	e.tasks.mu.Lock()
	defer e.tasks.mu.Unlock()
	t, err := e.Store.Task(ctx, a.TaskID())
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
	case out.end == turnFailed:
		t.State, t.Error = domain.TaskFailed, domain.Ptr(humanError(out.err))
	case out.end != turnCompleted:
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
	e.logTaskEnd(t)
	e.tasks.drop(t.ID)
	e.cancelTaskItems(ctx, t)
	if e.ctx.Err() != nil {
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
	items, _ := e.Store.ItemsByKind(ctx, t.ThreadID, []domain.ItemKind{domain.KindUserMessage, domain.KindBotMessage}, 0, 200)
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
	session := domain.TaskSession(t.WorkerID, t.ID)
	e.tasks.mu.Lock()
	cur, err := e.Store.Task(context.Background(), t.ID)
	if err == nil && !cur.Ended() {
		e.tasks.mu.Unlock()
		return // it was started again
	}
	e.mu.Lock()
	a := e.actors[session]
	delete(e.actors, session)
	e.mu.Unlock()
	e.tasks.mu.Unlock()
	if a != nil {
		a.stop()
	}
}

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
		if err != nil || !g.Has(owner.ID) {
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
	in := &input{kind: domain.TurnByTaskResults, message: message{itemID: it.ID, seq: it.Seq, source: t.Origin.Source},
		batchID: t.BatchID, origin: t.Origin, groupID: group, hops: t.Origin.Hops}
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
		e.groupRunnerFor(group).enqueue(&groupMsg{message: message{itemID: it.ID, seq: it.Seq}, botID: owner.ID, direct: in})
		return
	}
	if t.Origin.Beside {
		// The run goes on in a session of its own; the chat stays free.
		e.actorFor(domain.RoutineSession(owner.ID, t.Origin.RoutineID)).enqueue(in)
		return
	}
	e.actorFor(domain.ChatSession(owner.ID)).enqueue(in)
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
	if t.State == domain.TaskStopped {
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
		// Read it again: it may have been started again meanwhile, and a result
		// that came after that is not the one that was read.
		if cur, err := e.Store.Task(ctx, t.ID); err == nil && cur.Ended() && cur.DeliveredAt == nil &&
			domain.Deref(cur.FinishedAt).Equal(domain.Deref(t.FinishedAt)) {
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
		if a := e.existingActor(callerSession(ctx, botID, groupID)); a != nil && !same {
			same = originOf(a.currentInput(), a.currentTurnID()).ID == t.Origin.ID
		}
		if same {
			e.markDelivered(ctx, []domain.Task{t})
		}
	}
	e.Approvals.PassMarks(ctx, domain.TaskSession(t.WorkerID, t.ID), callerSession(ctx, botID, groupID), botID)
	return e.decorateTask(t), nil
}

func (e *Engine) ownTask(ctx context.Context, botID, id string) (domain.Task, error) {
	t, err := e.Store.Task(ctx, strings.TrimSpace(id))
	if err != nil || t.OwnerID != botID {
		return t, badTask("there is no task %q of yours; task_list shows them", id)
	}
	return t, nil
}

// dropWake hides a wake-up that has nothing to bring any more.
func (e *Engine) dropWake(ctx context.Context, in *input) {
	if it, err := e.Store.Item(ctx, in.itemID); err == nil {
		it.Status = domain.ItemCancelled
		_ = e.Writer.Update(ctx, &it)
	}
}
