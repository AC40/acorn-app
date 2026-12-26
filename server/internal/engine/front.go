package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"acorn/internal/domain"
	"acorn/internal/runtime"
)

// The chat stays free. When a turn of the chat takes longer than
// Config.FreeAfter and the user writes, a second session of the bot (a front
// session, domain.FrontSession) answers in the same thread, while
// the first one goes on with its work. The front session sees that work and
// can steer or stop it (the work_ tools). What was said
// there reaches the chat's own session with its next turn.

const (
	// maxFronts is how many front sessions a chat can have. The second is
	// for the time in which the first one takes long as well.
	maxFronts = 3
	// frontIdle closes a front session that is not needed any more.
	frontIdle = 2 * time.Minute
	// frontToldPrefix + bot id lists the turns of front sessions that the
	// chat's own session has not heard of.
	frontToldPrefix = "front_told:"
	maxFrontTold    = 40
	workSteps       = 8
	// apartFor is how long cut work that nobody continued is spoken of.
	apartFor = 24 * time.Hour
	// MainWork is the id of the chat's own turn for the tools of a front session.
	MainWork = "chat"
)

// fronts lists the front sessions of a chat, in order.
func (e *Engine) fronts(botID string) []*actor {
	e.mu.Lock()
	defer e.mu.Unlock()
	var out []*actor
	for n := 1; n <= maxFronts; n++ {
		if a := e.actors[domain.FrontSession(botID, n)]; a != nil {
			out = append(out, a)
		}
	}
	return out
}

func (e *Engine) frontOfTurn(botID, turnID string) *actor {
	for _, a := range e.fronts(botID) {
		if turnID == "" {
			continue
		}
		if a.currentTurnID() == turnID {
			return a
		}
		if in := a.currentInput(); in != nil && in.again != nil && slices.Contains(in.again.Turns, turnID) {
			return a // it goes on with that turn
		}
	}
	return nil
}

// queueActor finds the session where a message waits: s, or a front session
// when s is the chat.
func (e *Engine) queueActor(s domain.Session, itemID string) *actor {
	main := e.existingActor(s)
	all := []*actor{main}
	if s.Kind == domain.SessionChat {
		all = append(all, e.fronts(s.BotID)...)
	}
	for _, a := range all {
		if a == nil {
			continue
		}
		a.mu.Lock()
		found := a.findLocked(itemID) >= 0
		a.mu.Unlock()
		if found {
			return a
		}
	}
	return main
}

// --- letting messages go ---

// mayLeave says whether a waiting input can be answered by another session of
// the chat: words of the user, and results of background tasks for them.
func mayLeave(bot domain.Bot, in *input) bool {
	if in.steering || in.hold || in.callTask || in.others != "" || in.runID != "" || in.done != nil ||
		in.again != nil && in.again.By != byRestart || isSlashCommand(bot, in) {
		return false
	}
	switch in.kind {
	case domain.TurnByUser:
		return in.source == nil || in.source.Chat()
	case domain.TurnByTaskResults:
		return !in.origin.Owes()
	}
	return false
}

// keepFree gives the messages that wait behind a long turn to another session
// of the chat, or looks again when the turn has become long.
func (a *actor) keepFree() {
	e := a.e
	if e.cfg.FreeAfter < 0 || !a.isChat() && !a.isFront() || a.ctx.Err() != nil {
		return
	}
	a.freeMu.Lock() // one at a time: the messages keep their order
	defer a.freeMu.Unlock()
	a.mu.Lock()
	idle := a.turn == nil || len(a.queue) == 0
	a.mu.Unlock()
	if idle {
		return // the turn that starts next looks again
	}
	bot, err := e.Store.Bot(a.ctx, a.BotID)
	if err != nil {
		return
	}
	leaves := func(in *input) bool { return mayLeave(bot, in) }
	a.mu.Lock()
	t := a.turn
	if t == nil || t.cancelled || !slices.ContainsFunc(a.queue, leaves) {
		a.mu.Unlock()
		return
	}
	if wait := e.cfg.FreeAfter - time.Since(t.started); wait > 0 {
		a.lookAgainLocked(wait)
		a.mu.Unlock()
		return
	}
	a.mu.Unlock()
	to := e.freeSession(a)
	a.mu.Lock()
	if a.turn != t || t.cancelled {
		a.mu.Unlock()
		return
	}
	if to == nil {
		a.lookAgainLocked(max(e.cfg.FreeAfter/4, 10*time.Millisecond))
		a.mu.Unlock()
		return
	}
	var stay, move []*input
	for _, in := range a.queue {
		if leaves(in) {
			move = append(move, in)
		} else {
			stay = append(stay, in)
		}
	}
	a.queue = stay
	a.mu.Unlock()
	for _, in := range move {
		to.enqueue(in)
	}
	a.publishStatus()
}

func (a *actor) lookAgainLocked(after time.Duration) {
	if a.freeTimer != nil {
		a.freeTimer.Stop()
	}
	a.freeTimer = time.AfterFunc(after, a.keepFree)
}

// freeSession is the session of the chat that takes what from cannot get to
// (nil = none now). One that has just begun to answer goes first: the message
// that follows belongs to the same talk and waits for that answer.
func (e *Engine) freeSession(from *actor) *actor {
	sessions := []domain.Session{domain.ChatSession(from.BotID)}
	for n := 1; n <= maxFronts; n++ {
		sessions = append(sessions, domain.FrontSession(from.BotID, n))
	}
	var idle *actor
	var unused domain.Session
	for i, s := range sessions {
		a := e.existingActor(s)
		if a == nil {
			if i > 0 && unused.IsZero() {
				unused = s
			}
			continue
		}
		if a == from {
			continue
		}
		a.mu.Lock()
		t, waiting := a.turn, len(a.queue)
		young := t != nil && !t.cancelled && time.Since(t.started) < e.cfg.FreeAfter
		a.mu.Unlock()
		if young || t == nil && waiting > 0 {
			return a
		}
		if t == nil && idle == nil {
			idle = a
		}
	}
	if idle == nil && !unused.IsZero() {
		return e.actorFor(unused)
	}
	return idle
}

// ReleaseMessage lets a message leave that was held back for steering.
func (e *Engine) ReleaseMessage(botID, itemID string) {
	a := e.existingActor(domain.ChatSession(botID))
	if a == nil {
		return
	}
	a.mu.Lock()
	if i := a.findLocked(itemID); i >= 0 {
		a.queue[i].hold = false
	}
	a.mu.Unlock()
	go a.keepFree()
}

// --- status ---

// withFronts adds the front sessions to the status of the chat. While only
// they work, the chat shows what they do.
func (e *Engine) withFronts(botID string, st domain.BotStatus) domain.BotStatus {
	for _, f := range e.fronts(botID) {
		fs := f.status()
		st.Queue = append(slices.Clone(st.Queue), fs.Queue...)
		st.QueueLength += fs.QueueLength
		if fs.CurrentTurnID == nil {
			continue
		}
		st.Answers = append(st.Answers, domain.AnswerNow{TurnID: *fs.CurrentTurnID, State: fs.State, Detail: fs.Detail, Doing: fs.Doing})
		switch {
		case st.CurrentTurnID == nil:
			st.Free = true // the chat's own session has nothing to do
			st.State, st.Detail, st.Doing, st.CurrentTurnID, st.CanSteer = fs.State, fs.Detail, fs.Doing, fs.CurrentTurnID, fs.CanSteer
		case fs.State == domain.StateWaitingApproval && st.State != domain.StateWaitingApproval:
			st.State, st.Detail = fs.State, fs.Detail
		}
	}
	return st
}

// --- its session ---

// frontPrompt says what a front session is for. tasks: it can start background tasks.
func frontPrompt(tasks bool) string {
	long := "Anything longer waits until your running work is done; say so."
	if tasks {
		long = "Anything longer is a new background task (task_start)."
	}
	return `
## This session

You talk with the user in your chat while your work there goes on in another session of yours. To the user you are one: speak of that work as your own ("I am still comparing the prices"), and do not explain sessions. The note at the start of each message says what the work is and how far it is.

- Answer now and keep it short. A few quick look-ups are fine. ` + long + `
- When the user asks how the work goes and the note does not say enough, look with work_read.
- When the user says something that concerns the running work (a correction, an addition, an answer it needs), pass it on with work_message, complete, then say in one sentence that you take it into account. When they want it to stop, use work_stop.
- Leave the running work itself alone: do not do it here a second time and do not change the files it works on. Its answer comes to the chat by itself, so do not repeat it or promise to report it.
- When it waits for the user's approval, they answer on the card in the chat; you cannot answer for them.
`
}

// chatPrompt is how the chat's own session keeps its turns short.
const chatPrompt = `
## Keep the chat free

The user wants to go on talking with you at any time, so a turn in this chat is short.

- Answer directly what takes you up to about 20 seconds: a question you can answer, one or two look-ups, a small change, a message to save or send.
- Give everything longer to a background task with task_start, right away and without asking: research, reading many pages or files, writing code, builds, work in a browser or an app, and any job whose length you cannot tell. The task gets the recent chat as background; still write the goal and what the answer must hold. When you notice in the middle of a turn that it takes longer than you thought, hand the rest over.
- After you start it, say in one short sentence what you do now, as your own work, and end your turn. Do not explain that it runs in the background and do not ask the user whether it should: how the work is done is your matter.
- When the result wakes you, tell the user the result itself, complete, as if you had done it in this chat.
- When the user adds to a job that runs, corrects it or asks how it goes, use task_message or task_read. Do not start the same job twice.
`

// frontNote is what a front session is told in front of every message: what
// runs now and what the chat got since it last looked.
func (a *actor) frontNote(ctx context.Context, bot domain.Bot, in *input) string {
	var b strings.Builder
	b.WriteString("[")
	works := a.e.ChatWorks(ctx, a.Session)
	if len(works) == 0 {
		b.WriteString("Nothing else runs in this chat right now.")
	}
	for i, w := range works {
		if i > 0 {
			b.WriteString("\n")
		}
		fmt.Fprintf(&b, "You also work on this in the chat right now (id %q, for %s, %s): %q.", w.ID, time.Since(w.StartedAt).Round(time.Second), w.State, w.Title)
		if n := len(w.LastSteps); n > 0 {
			fmt.Fprintf(&b, " It has taken %d steps; the latest: %s.", w.Steps, strings.Join(w.LastSteps[max(0, n-4):], "; "))
		}
	}
	if a.rtHolds {
		own := a.ownTurns
		lines, _ := a.e.recentTalk(ctx, bot, 0, 4*recentMessages, func(it domain.Item) bool {
			return it.Seq > a.seenSeq && it.ID != in.itemID && !slices.Contains(own, domain.Deref(it.TurnID))
		})
		if len(lines) > 0 {
			b.WriteString("\nNew in the chat since your last answer here:\n" + strings.Join(lines, ""))
		}
	}
	if len(works) > 0 {
		b.WriteString("\nAll of that goes on by itself and its answer comes to the chat: do no step of it here. Deal only with the message below, and never speak of sessions to the user.")
	}
	b.WriteString("]\n\n")
	a.seenSeq, _ = a.e.Store.LastSeq(ctx, bot.ThreadID)
	a.ownTurns = append(a.ownTurns, in.runTurn)
	return b.String()
}

// recentTalk lists the latest messages of the chat before an item (0 = all)
// that want selects, at most so many. cut: there are more than fit.
func (e *Engine) recentTalk(ctx context.Context, bot domain.Bot, before int64, most int, want func(domain.Item) bool) (lines []string, cut bool) {
	items, err := e.itemsSeen(ctx, bot.ID, bot.ThreadID, handoffKinds, before, most+20)
	if err != nil {
		return nil, false
	}
	return latestLines(items, handoffCharBudget/2, most, func(it domain.Item) string {
		if notSaid(it) || it.Kind == domain.KindCompaction || !want(it) {
			return ""
		}
		t, ok := handoffTurn(bot, it)
		if !ok {
			return ""
		}
		return t.Author + ": " + t.Text + "\n"
	})
}

// notSaid: it waits, or it was taken back.
func notSaid(it domain.Item) bool {
	return it.Status == domain.ItemQueued || it.Status == domain.ItemCancelled
}

// latestLines writes the newest ones that fit into a budget of characters, at
// most so many, oldest first. line returns "" for one that is left out.
func latestLines[T any](all []T, budget, most int, line func(T) string) (lines []string, cut bool) {
	for _, x := range slices.Backward(all) {
		l := line(x)
		if l == "" {
			continue
		}
		if budget -= len(l); budget < 0 || len(lines) >= most {
			cut = true
			break
		}
		lines = append(lines, l)
	}
	slices.Reverse(lines)
	return lines, cut
}

// --- what the chat's own session learns ---

func (e *Engine) frontTold(ctx context.Context, botID string) []string {
	ids, _ := loadState[[]string](ctx, e, frontToldPrefix+botID)
	return ids
}

// noteFront remembers a turn that the chat's own session does not know.
func (e *Engine) noteFront(ctx context.Context, botID, turnID string) {
	e.newsMu.Lock()
	defer e.newsMu.Unlock()
	ids := append(e.frontTold(ctx, botID), turnID)
	ids = ids[max(0, len(ids)-maxFrontTold):]
	e.saveState(ctx, frontToldPrefix+botID, ids)
}

// addFrontTalk puts what was said in front sessions before an input of the
// chat's own session.
func (a *actor) addFrontTalk(ctx context.Context, bot domain.Bot, in *input, blocks []runtime.ContentBlock) []runtime.ContentBlock {
	if !a.isChat() || isSlashCommand(bot, in) || len(blocks) == 0 {
		return blocks
	}
	e := a.e
	e.newsMu.Lock()
	told := e.frontTold(ctx, bot.ID)
	var ids []string  // told now
	var open []string // told again later: with the answer, or once this work is done
	for _, id := range told {
		switch {
		case in.again != nil && slices.Contains(in.again.Turns, id):
			// this session does that work now
		case in.again != nil && !e.turnCompleted(ctx, id):
			// Work that goes on must not take up what another session was
			// asked: that goes on, or waits for "Continue", by itself.
			open = append(open, id)
		case e.frontOfTurn(bot.ID, id) != nil:
			ids, open = append(ids, id), append(open, id)
		default:
			ids = append(ids, id)
		}
	}
	if len(told) > 0 {
		if len(open) > 0 {
			e.saveState(ctx, frontToldPrefix+bot.ID, open)
		} else {
			e.dropState(ctx, frontToldPrefix+bot.ID)
		}
	}
	e.newsMu.Unlock()
	if len(ids) == 0 || !a.rtHolds {
		return blocks // a new session gets the thread itself
	}
	a.markFronts(ctx, bot)
	lines, _ := e.recentTalk(ctx, bot, 0, 4*recentMessages, func(it domain.Item) bool {
		return it.ID != in.itemID && slices.Contains(ids, domain.Deref(it.TurnID))
	})
	if len(lines) == 0 {
		return blocks
	}
	text := "[While you worked in this chat, you also talked with the user in another session of yours. This was said there:\n" + strings.Join(lines, "")
	if slices.ContainsFunc(open, func(id string) bool { return slices.Contains(ids, id) }) {
		text += "(You are still answering the last message there; do not answer it here.)\n"
	}
	out := slices.Clone(blocks)
	out[0].Text = text + "The user can see all this in the thread.]\n\n" + out[0].Text
	return out
}

func (e *Engine) turnCompleted(ctx context.Context, id string) bool {
	t, err := e.Store.Turn(ctx, id)
	return err == nil && t.Status == domain.TurnCompleted
}

// addApart names the messages of the chat that are not part of this input
// but have no answer yet, because a stop of the server cut their work off.
// Without it a session finds them in the thread and does them a second time.
func (a *actor) addApart(ctx context.Context, bot domain.Bot, in *input, blocks []runtime.ContentBlock) []runtime.ContentBlock {
	if !a.isChat() && !a.isFront() || len(blocks) == 0 || isSlashCommand(bot, in) {
		return blocks
	}
	apart := slices.Clone(in.apart)
	for _, text := range a.e.waitsForContinue(ctx, bot, in) {
		if !slices.Contains(apart, text) {
			apart = append(apart, text)
		}
	}
	if len(apart) == 0 {
		return blocks
	}
	var b strings.Builder
	b.WriteString("[These messages of the chat are not finished, because the server restarted. Each goes on by itself, or waits until the user presses Continue on its card. Do no part of them here")
	if in.again == nil {
		b.WriteString(", unless the message below asks you to")
	}
	b.WriteString(":\n")
	for _, text := range apart {
		fmt.Fprintf(&b, "- %q\n", text)
	}
	b.WriteString("]\n\n")
	out := slices.Clone(blocks)
	out[0].Text = b.String() + out[0].Text
	return out
}

// waitsForContinue lists the messages of the chat whose work a restart cut
// off and that wait for the user, except the one in takes up.
func (e *Engine) waitsForContinue(ctx context.Context, bot domain.Bot, in *input) []string {
	items, err := e.Store.ItemsByKind(ctx, bot.ThreadID, []domain.ItemKind{domain.KindError}, 0, 2*maxFronts)
	if err != nil {
		return nil
	}
	var out []string
	for _, it := range items {
		var d domain.ErrorData
		_ = json.Unmarshal(it.Data, &d)
		r := d.Recovery
		if r == nil || r.Cause != domain.CauseInterrupted || r.State == domain.RecoveryResumed || len(r.Turns) == 0 ||
			e.cfg.Now().Sub(it.CreatedAt) > apartFor || in.again != nil && slices.Contains(in.again.Turns, r.Turns[len(r.Turns)-1]) {
			continue
		}
		t, err := e.Store.Turn(ctx, r.Turns[len(r.Turns)-1])
		if err != nil {
			continue
		}
		if asked, err := e.Store.Item(ctx, t.InputItemID); err == nil {
			if text := e.askedIn(ctx, bot.ID, asked); text != "" {
				out = append(out, text)
			}
		}
	}
	return out
}

// askedIn is what the user asked in an item, in short ("" = nothing).
func (e *Engine) askedIn(ctx context.Context, botID string, it domain.Item) string {
	if it.Kind != domain.KindUserMessage {
		return ""
	}
	return domain.Truncate(oneLine(e.oneSeen(ctx, botID, it)), 300)
}

// markFronts passes on what the front sessions have read.
func (a *actor) markFronts(ctx context.Context, bot domain.Bot) {
	for _, f := range a.e.fronts(bot.ID) {
		a.e.Approvals.PassMarks(ctx, f.Session, a.Session, bot.ID)
	}
}

// --- seeing and steering the work ---

// ChatWork is a running turn of a chat, for another session of the same bot.
type ChatWork struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	State     string    `json:"state"`
	StartedAt time.Time `json:"startedAt"`
	Steps     int       `json:"steps"`
	LastSteps []string  `json:"lastSteps,omitempty"`
}

// chatSessions are the sessions of a chat by the ids the tools use.
func (e *Engine) chatSessions(botID string) (ids []string, actors []*actor) {
	if a := e.existingActor(domain.ChatSession(botID)); a != nil {
		ids, actors = append(ids, MainWork), append(actors, a)
	}
	for _, a := range e.fronts(botID) {
		ids, actors = append(ids, MainWork+a.ID), append(actors, a)
	}
	return ids, actors
}

// ChatWorks lists what the other sessions of the chat work on, for a front
// session. Any other session gets nothing.
func (e *Engine) ChatWorks(ctx context.Context, front domain.Session) []ChatWork {
	if front.Kind != domain.SessionFront {
		return nil
	}
	bot, err := e.Store.Bot(ctx, front.BotID)
	if err != nil {
		return nil
	}
	ids, actors := e.chatSessions(bot.ID)
	var out []ChatWork
	for i, a := range actors {
		if a.Session == front {
			continue
		}
		a.mu.Lock()
		t, waiting := a.turn, len(a.approvals) > 0
		a.mu.Unlock()
		if t == nil || t.cancelled {
			continue
		}
		w := ChatWork{ID: ids[i], Title: domain.Truncate(oneLine(workTitle(t.in)), 300), State: "running", StartedAt: t.started}
		if waiting {
			w.State = "waits for the user to answer a request in the chat"
		}
		items, _ := e.Store.TurnItems(ctx, bot.ThreadID, t.id)
		for _, it := range items {
			switch it.Kind {
			case domain.KindToolCall:
				var d domain.ToolCallData
				_ = json.Unmarshal(it.Data, &d)
				w.Steps++
				w.LastSteps = append(w.LastSteps, domain.Truncate(oneLine(d.Title), 160)+" ("+d.Status+")")
			case domain.KindAssistantMessage:
				if text := oneLine(domain.Deref(it.Text)); text != "" {
					w.LastSteps = append(w.LastSteps, "said: "+domain.Truncate(text, 300))
				}
			}
		}
		w.LastSteps = w.LastSteps[max(0, len(w.LastSteps)-workSteps):]
		out = append(out, w)
	}
	return out
}

func workTitle(in *input) string {
	switch {
	case in.routine != nil:
		return "Run of the routine " + in.routine.Name
	case in.kind == domain.TurnByTaskResults:
		return "Going through the results of background tasks"
	case in.kind == domain.TurnByBot:
		return "Message from another bot: " + in.text
	case in.text == "" && len(in.attachments) > 0:
		return "Files from the user"
	}
	return in.text
}

func (e *Engine) workActor(front domain.Session, id string) (*actor, error) {
	ids, actors := e.chatSessions(front.BotID)
	i := slices.Index(ids, id)
	if id == "" { // the only one that runs
		for k, a := range actors {
			if a.Session != front && a.currentTurnID() != "" {
				if i >= 0 {
					return nil, badTask("more than one thing runs in the chat; name it by its id from work_read")
				}
				i = k
			}
		}
	}
	if i < 0 || actors[i].Session == front || actors[i].currentTurnID() == "" {
		return nil, badTask("this work has ended; its answer is in the chat")
	}
	return actors[i], nil
}

// MessageWork gives the running work of the chat a message from a front
// session. now is false when the brain can only read it after its turn.
func (e *Engine) MessageWork(ctx context.Context, front domain.Session, id, text string) (now bool, err error) {
	if strings.TrimSpace(text) == "" {
		return false, badTask("the message is empty")
	}
	a, err := e.workActor(front, id)
	if err != nil {
		return false, err
	}
	bg := context.WithoutCancel(ctx)
	e.Approvals.PassMarks(bg, front, a.Session, a.BotID) // before the brain has it
	a.mu.Lock()
	t, can := a.turn, a.canSteerLocked()
	a.mu.Unlock()
	text = "You talked with the user in another session of yours and pass this on to your work here. Take it into account, then go on; do not answer it on its own.\n\n" + text
	if can {
		t.host.breakText(func() {})
		sctx, cancel := context.WithTimeout(bg, steerTimeout)
		err = t.rt.(runtime.Steerer).Steer(sctx, []runtime.ContentBlock{{Type: "text", Text: "[System notice from Acorn, while you are working]\n\n" + text}})
		cancel()
		if err == nil {
			return true, nil
		}
		if !errors.Is(err, runtime.ErrNoTurn) && !errors.Is(err, runtime.ErrUnsupported) {
			return false, err
		}
	}
	a.mu.Lock()
	a.queue = slices.Insert(a.queue, 0, &input{kind: domain.TurnBySystem, message: message{text: text}})
	a.mu.Unlock()
	a.publishStatus()
	a.poke()
	return false, nil
}

// StopWorkOf stops running work of the chat for a front session.
func (e *Engine) StopWorkOf(front domain.Session, id string) error {
	a, err := e.workActor(front, id)
	if err == nil {
		a.cancelTurn()
	}
	return err
}

// CancelInput stops the turn that answers an item, in any session of the chat.
func (e *Engine) CancelInput(botID string, match func(itemID string) bool) bool {
	_, actors := e.chatSessions(botID)
	for _, a := range actors {
		if in := a.currentInput(); in != nil && in.itemID != "" && match(in.itemID) {
			return a.cancelTurnIf(func(t *turnState) bool { return t.in == in })
		}
	}
	return false
}
