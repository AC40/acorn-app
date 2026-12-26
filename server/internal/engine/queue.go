package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"acorn/internal/domain"
	"acorn/internal/runtime"
)

// Queue errors.
var (
	// ErrCannotSteer: the running turn cannot take a message (no turn, or
	// a brain without steering, or a slash command).
	ErrCannotSteer = errors.New("this message cannot be given to the running turn")
	// ErrSteerNotReady: the turn's brain is still starting.
	ErrSteerNotReady = errors.New("the bot is still starting its turn")
)

// Steer outcomes.
const (
	// SteerSteered: the running turn took the message.
	SteerSteered = "steered"
	// SteerNext: no turn could take it (the turn had just ended); it is
	// first in the queue and runs next.
	SteerNext = "next"
)

// steerTimeout bounds the steering call to the brain.
const steerTimeout = 20 * time.Second

func queueOrderKey(botID string) string { return "queue_order:" + botID }

// queueIDsLocked lists the items of the waiting inputs in run order.
func (a *actor) queueIDsLocked() []string {
	ids := make([]string, 0, len(a.queue))
	for _, in := range a.queue {
		if in.itemID != "" && !in.callTask && in.again == nil {
			ids = append(ids, in.itemID)
		}
	}
	return ids
}

// findLocked returns the index of the queued input of itemID, -1 if none.
func (a *actor) findLocked(itemID string) int {
	for i, in := range a.queue {
		if in.itemID == itemID && itemID != "" && !in.callTask && in.again == nil {
			return i
		}
	}
	return -1
}

// canSteerLocked reports whether the running turn's brain takes messages.
func (a *actor) canSteerLocked() bool {
	if a.turn == nil || a.turn.rt == nil || a.turn.cancelled {
		return false
	}
	s, ok := a.turn.rt.(runtime.Steerer)
	return ok && s.CanSteer()
}

// saveOrder stores the order of the queue, so a restart keeps it.
func (a *actor) saveOrder(ctx context.Context) {
	if a.isFront() || a.Kind == domain.SessionSide || a.Kind == domain.SessionTask {
		return // the order that is kept is that of the chat; a task takes what waits in its thread, in order
	}
	a.mu.Lock()
	ids := a.queueIDsLocked()
	a.mu.Unlock()
	_ = a.e.Store.SetSetting(context.WithoutCancel(ctx), queueOrderKey(a.BotID), string(domain.MustJSON(ids)))
}

func (a *actor) moveFirstLocked(i int) {
	in := a.queue[i]
	a.queue = slices.Insert(slices.Delete(a.queue, i, i+1), 0, in)
}

// userQueuedLocked finds a waiting user message of the bot (actor locked by the
// caller). The error is ErrNotQueued when its turn took it already, or it
// is being steered.
func (a *actor) userQueuedLocked(itemID string) (int, *input, error) {
	i := a.findLocked(itemID)
	if i < 0 {
		return -1, nil, ErrNotQueued
	}
	in := a.queue[i]
	if in.kind != domain.TurnByUser || in.steering {
		return -1, nil, ErrNotQueued
	}
	return i, in, nil
}

// EditQueued changes a waiting message: text, attachments, mentions, the
// message it replies to and quotes (all replaced by m). Voice and clientId stay. It
// fails with ErrNotQueued once the message's turn started.
func (e *Engine) EditQueued(ctx context.Context, botID, itemID string, m MessageInput) (domain.Item, error) {
	bot, err := e.Store.Bot(ctx, botID)
	if err != nil {
		return domain.Item{}, err
	}
	if m.ReplyTo == itemID {
		return domain.Item{}, fmt.Errorf("%w: a message cannot reply to itself", ErrBadReply)
	}
	msg, err := e.checkMessage(ctx, bot.ThreadID, m)
	if err != nil {
		return domain.Item{}, err
	}
	a := e.queueActor(domain.ChatSession(botID), itemID)
	if a == nil {
		return domain.Item{}, ErrNotQueued
	}
	// The item is written while the actor is locked: the actor takes an
	// input from the queue under the same lock, so the turn either sees the
	// edit or the edit is refused; an edit can never land after the start.
	a.mu.Lock()
	defer a.mu.Unlock()
	_, in, err := a.userQueuedLocked(itemID)
	if err != nil {
		return domain.Item{}, err
	}
	it, err := e.Store.Item(ctx, itemID)
	if err != nil {
		return domain.Item{}, err
	}
	if it.Status != domain.ItemQueued {
		return domain.Item{}, ErrNotQueued
	}
	var d domain.UserMessageData
	_ = json.Unmarshal(it.Data, &d)
	now := e.cfg.Now()
	d.Attachments, d.Mentions, d.ReplyTo, d.Quotes, d.Edited = msg.attachments, msg.mentions, msg.replyTo, msg.quotes, &now
	it.Text, it.Data = domain.Ptr(m.Text), domain.MustJSON(d)
	if err := e.Writer.Update(context.WithoutCancel(ctx), &it); err != nil {
		return domain.Item{}, err
	}
	in.text, in.attachments, in.mentions, in.replyTo, in.quotes = msg.text, msg.attachments, msg.mentions, msg.replyTo, msg.quotes
	return it, nil
}

// SendQueuedNow puts a waiting message first and stops the running turn
// (as Stop does), so it runs next. stopped says whether a turn was stopped.
func (e *Engine) SendQueuedNow(ctx context.Context, s domain.Session, itemID string) (bool, error) {
	a := e.queueActor(s, itemID)
	if a == nil {
		return false, ErrNotQueued
	}
	a.mu.Lock()
	i, _, err := a.userQueuedLocked(itemID)
	if err != nil {
		a.mu.Unlock()
		return false, err
	}
	a.moveFirstLocked(i)
	a.mu.Unlock()
	a.saveOrder(ctx)
	a.publishStatus()
	stopped := a.cancelTurn()
	a.poke()
	return stopped, nil
}

// ReorderQueue sets the order of the waiting user messages. ids lists them
// in the new order; queued messages not listed follow in their old order,
// unknown ids are ignored. Other inputs (bot messages, routine runs) keep
// their places. Returns the new queue (BotStatus.Queue).
func (e *Engine) ReorderQueue(ctx context.Context, botID string, ids []string) ([]string, error) {
	a := e.actorFor(domain.ChatSession(botID))
	a.mu.Lock()
	var slots []int
	byID := map[string]*input{}
	for i, in := range a.queue {
		if in.kind == domain.TurnByUser && in.itemID != "" {
			slots = append(slots, i)
			byID[in.itemID] = in
		}
	}
	order := make([]*input, 0, len(slots))
	used := map[string]bool{}
	for _, id := range ids {
		if in := byID[id]; in != nil && !used[id] {
			order, used[id] = append(order, in), true
		}
	}
	for _, i := range slots {
		if in := a.queue[i]; !used[in.itemID] {
			order = append(order, in)
		}
	}
	// A message being steered stays first; it leaves the queue in a moment.
	for k, i := range slots {
		a.queue[i] = order[k]
	}
	for i, in := range a.queue {
		if in.steering {
			a.moveFirstLocked(i)
			break
		}
	}
	out := a.queueIDsLocked()
	a.mu.Unlock()
	a.saveOrder(ctx)
	a.publishStatus()
	return out, nil
}

// SteerQueued gives a waiting message to the running turn without stopping
// it. When the turn ended before the message got in, the message is first
// in the queue and runs next (outcome SteerNext). ErrCannotSteer when the
// brain cannot take messages while it works.
func (e *Engine) SteerQueued(ctx context.Context, s domain.Session, itemID string) (domain.Item, string, error) {
	bot, err := e.Store.Bot(ctx, s.BotID)
	if err != nil {
		return domain.Item{}, "", err
	}
	a := e.queueActor(s, itemID)
	if a == nil {
		return domain.Item{}, "", ErrNotQueued
	}
	a.mu.Lock()
	i, in, err := a.userQueuedLocked(itemID)
	if err != nil {
		a.mu.Unlock()
		return domain.Item{}, "", err
	}
	t := a.turn
	switch {
	case t == nil || t.cancelled:
		// Nothing runs (or the turn is stopping): it is the next turn.
		a.moveFirstLocked(i)
		a.mu.Unlock()
		a.saveOrder(ctx)
		a.publishStatus()
		a.poke()
		it, err := e.Store.Item(ctx, itemID)
		return it, SteerNext, err
	case isSlashCommand(bot, in):
		a.mu.Unlock()
		return domain.Item{}, "", ErrCannotSteer
	case t.rt == nil:
		a.mu.Unlock()
		return domain.Item{}, "", ErrSteerNotReady
	case !a.canSteerLocked():
		a.mu.Unlock()
		return domain.Item{}, "", ErrCannotSteer
	}
	// First in the queue and marked: the actor does not start it while the
	// brain is asked, and edits and removal are refused.
	in.steering = true
	a.moveFirstLocked(i)
	steerer := t.rt.(runtime.Steerer)
	a.mu.Unlock()

	serr := e.steerInto(ctx, bot, a, t, steerer, in)
	if serr != nil {
		a.mu.Lock()
		in.steering = false
		a.mu.Unlock()
		a.saveOrder(ctx)
		a.publishStatus()
		a.poke()
		if errors.Is(serr, runtime.ErrNoTurn) {
			it, err := e.Store.Item(ctx, itemID)
			return it, SteerNext, err
		}
		if errors.Is(serr, runtime.ErrUnsupported) {
			return domain.Item{}, "", ErrCannotSteer
		}
		e.Log.Warn("engine: steer", "session", s, "err", serr)
		return domain.Item{}, "", serr
	}
	// The item says that the brain has it before the message leaves the
	// queue: a task ends only with an empty queue, and its report tells
	// what the user wrote in it.
	it, err := e.steered(context.WithoutCancel(ctx), itemID, t.id)
	a.mu.Lock()
	in.steering = false
	if j := a.findLocked(itemID); j >= 0 {
		a.queue = slices.Delete(a.queue, j, j+1)
	}
	a.mu.Unlock()
	a.saveOrder(ctx)
	a.poke() // the turn may have ended meanwhile
	if err != nil {
		return it, "", err
	}
	a.publishStatus()
	return it, SteerSteered, nil
}

// steerInto gives a message to the brain that works on turn t.
func (e *Engine) steerInto(ctx context.Context, bot domain.Bot, a *actor, t *turnState, s runtime.Steerer, in *input) error {
	a.markRead(ctx, bot, in, t.id) // before the brain has it
	content, told := e.promptContent(ctx, bot, &input{kind: domain.TurnByUser, steered: true, message: in.message,
		taskFollowUp: in.taskFollowUp, taskFrom: in.taskFrom})
	ctx = context.WithoutCancel(ctx)
	// The message goes after everything the turn wrote so far, and the
	// answer that streams now is closed: what the bot writes once it has
	// the message shows below it.
	t.host.breakText(func() {
		if it, err := e.Store.Item(ctx, in.itemID); err == nil {
			_, _ = e.Store.MoveItemToEnd(ctx, &it)
		}
	})
	sctx, cancel := context.WithTimeout(ctx, steerTimeout)
	defer cancel()
	if err := s.Steer(sctx, content); err != nil {
		return err
	}
	e.setReactionsTold(ctx, told.key, told.upTo)
	return nil
}

// steered says in the item of a message that the brain got it during a turn.
func (e *Engine) steered(ctx context.Context, itemID, turnID string) (domain.Item, error) {
	it, err := e.Store.Item(ctx, itemID)
	if err != nil {
		return it, err
	}
	it.Status, it.TurnID = domain.ItemDone, &turnID
	if it.Kind == domain.KindUserMessage {
		d := userData(it)
		d.Steered = true
		it.Data = domain.MustJSON(d)
	}
	err = e.Writer.Update(ctx, &it) // sets the time of the change in it
	return it, err
}

// restoreOrder sorts restored inputs by the saved queue order (unknown
// ones keep their place after the known ones).
func (e *Engine) restoreOrder(ctx context.Context, botID string, ins []*input) []*input {
	raw, err := e.Store.Setting(ctx, queueOrderKey(botID))
	if err != nil || raw == "" {
		return ins
	}
	var ids []string
	if json.Unmarshal([]byte(raw), &ids) != nil {
		return ins
	}
	pos := map[string]int{}
	for i, id := range ids {
		pos[id] = i
	}
	slices.SortStableFunc(ins, func(x, y *input) int {
		px, okx := pos[x.itemID]
		py, oky := pos[y.itemID]
		switch {
		case okx && oky:
			return px - py
		case okx:
			return -1
		case oky:
			return 1
		}
		return 0
	})
	return ins
}
