package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"

	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/threads"
)

// groupMsg is a user message waiting in a group.
type groupMsg struct {
	itemID      string
	seq         int64
	text        string
	attachments []domain.AttachmentRef
	voice       bool
	mentions    []domain.Mention
	replyTo     *domain.ReplyRef
	quotes      []domain.Quote

	// direct is a turn for one member (botID) that no message asked for: it
	// reads the results of its background tasks.
	botID  string
	direct *input
}

// groupRunner works through a group's user messages one at a time.
type groupRunner struct {
	e    *Engine
	id   string
	ctx  context.Context
	quit context.CancelFunc
	wake chan struct{}
	done chan struct{}

	mu        sync.Mutex
	queue     []*groupMsg
	curMsg    *groupMsg
	curBot    string // the member answering now
	waiting   int    // members still to answer in this round
	cancelled bool   // the user stopped this round
	lastPub   domain.GroupStatus
}

func (e *Engine) groupRunnerFor(groupID string) *groupRunner {
	e.mu.Lock()
	defer e.mu.Unlock()
	if r, ok := e.groups[groupID]; ok {
		return r
	}
	parent := e.ctx
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithCancel(parent)
	r := &groupRunner{e: e, id: groupID, ctx: ctx, quit: cancel, wake: make(chan struct{}, 1), done: make(chan struct{})}
	e.groups[groupID] = r
	e.wg.Add(1)
	go func() {
		defer e.wg.Done()
		r.run()
	}()
	return r
}

func (r *groupRunner) enqueue(m *groupMsg) {
	r.mu.Lock()
	r.queue = append(r.queue, m)
	r.mu.Unlock()
	r.e.publishGroupStatus(r.id)
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

func (r *groupRunner) removeQueued(itemID string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i, m := range r.queue {
		if m.itemID == itemID {
			r.queue = append(r.queue[:i], r.queue[i+1:]...)
			return true
		}
	}
	return false
}

func (r *groupRunner) stop() {
	r.quit()
	<-r.done
}

// cancelRound stops the member answering now and drops the others of the
// round. Later messages in the queue still run.
func (r *groupRunner) cancelRound() bool {
	r.mu.Lock()
	if r.curMsg == nil || r.cancelled {
		r.mu.Unlock()
		return false
	}
	r.cancelled = true
	key := actorKey(r.curBot, r.id)
	r.mu.Unlock()
	if a := r.e.existingActor(key); a != nil {
		a.cancelTurn()
	}
	return true
}

func (r *groupRunner) run() {
	defer close(r.done)
	for {
		r.mu.Lock()
		var m *groupMsg
		if len(r.queue) > 0 {
			m = r.queue[0]
			r.queue = r.queue[1:]
			r.curMsg, r.cancelled = m, false
		}
		r.mu.Unlock()
		if r.ctx.Err() != nil {
			return
		}
		if m != nil {
			r.round(m)
			r.mu.Lock()
			r.curMsg, r.curBot, r.waiting = nil, "", 0
			r.mu.Unlock()
			r.e.publishGroupStatus(r.id)
			if g, err := r.e.Group(r.ctx, r.id); err == nil {
				r.e.Bus.Publish(events.TypeGroupUpdated, g)
			}
			continue
		}
		select {
		case <-r.ctx.Done():
			return
		case <-r.wake:
		}
	}
}

// round answers one user message: the routed members answer one after the
// other; what a member's answer asks of other members (@handle) adds them.
func (r *groupRunner) round(m *groupMsg) {
	e := r.e
	ctx := r.ctx
	g, err := e.Store.Group(ctx, r.id)
	if err != nil {
		return
	}
	if m.direct != nil {
		r.directTurn(g, m)
		return
	}
	queue := e.route(ctx, g, m)
	if len(queue) == 0 {
		r.finishMsg(m, "This group has no bots. Add one in the group's settings.")
		return
	}
	var mentions []domain.Mention
	for _, x := range m.mentions {
		if x.Kind == domain.MentionBot {
			// Members of the group are routing, not context.
			if everyoneWords[x.ID] {
				continue
			}
			if b, err := e.Store.Bot(ctx, x.ID); err == nil && isMember(g, b.ID) {
				continue
			}
		}
		mentions = append(mentions, x)
	}
	routed := len(queue)
	answered := map[string]bool{}
	botReplies := 0
	noted := false
	for len(queue) > 0 {
		t := queue[0]
		queue = queue[1:]
		r.mu.Lock()
		stopped := r.cancelled
		r.curBot, r.waiting = t.botID, len(queue)
		r.mu.Unlock()
		if stopped || ctx.Err() != nil {
			break
		}
		if cur, err := e.Store.Group(ctx, r.id); err != nil || !isMember(cur, t.botID) {
			continue // the member left meanwhile
		}
		handoffs := 0
		if t.reason == reasonLead {
			handoffs = g.MaxAnswers - 1
		}
		in := &input{kind: triggerGroup, itemID: m.itemID, seq: m.seq, text: m.text, attachments: m.attachments,
			voice: m.voice, mentions: mentions, replyTo: m.replyTo, quotes: m.quotes,
			groupID: r.id, groupReason: t.reason, groupBy: t.by, groupHandoffs: handoffs, done: make(chan turnOutcome, 1)}
		e.actorFor(actorKey(t.botID, r.id)).enqueue(in)
		e.publishGroupStatus(r.id)
		var out turnOutcome
		select {
		case out = <-in.done:
		case <-ctx.Done():
			return
		}
		answered[t.botID] = true
		if out.cancelled || out.err != nil || out.final == "" {
			continue
		}
		members := e.memberBots(ctx, g)
		named, _ := memberRefs(out.final, members)
		for _, id := range named {
			if id == t.botID || queued(queue, id) {
				continue
			}
			if t.reason == reasonLead {
				// The lead routes a plain message: up to maxAnswers in all.
				if routed >= g.MaxAnswers || answered[id] {
					continue
				}
				routed++
				queue = append(queue, groupTarget{botID: id, reason: reasonHandoff, by: t.botID})
				continue
			}
			// Members asking each other: a loop guard per user message and
			// the bot-pair guard (D15).
			if botReplies >= e.cfg.HopLimit || !e.pairs.allow(t.botID, id, e.cfg.Now()) {
				if !noted {
					noted = true
					r.note(ctx, g, "Bot conversation paused: too many messages between bots for one message. Write to the group to continue.")
				}
				continue
			}
			botReplies++
			queue = append(queue, groupTarget{botID: id, reason: reasonBotMention, by: t.botID})
		}
	}
	// A message nobody started (all members left, or stopped before the
	// first turn) must not stay queued.
	r.finishMsg(m, "")
}

// directTurn runs a turn of one member.
func (r *groupRunner) directTurn(g domain.Group, m *groupMsg) {
	if !isMember(g, m.botID) {
		return
	}
	r.mu.Lock()
	r.curBot = m.botID
	r.mu.Unlock()
	m.direct.done = make(chan turnOutcome, 1)
	r.e.actorFor(actorKey(m.botID, r.id)).enqueue(m.direct)
	r.e.publishGroupStatus(r.id)
	select {
	case <-m.direct.done:
	case <-r.ctx.Done():
	}
}

func queued(q []groupTarget, id string) bool {
	for _, t := range q {
		if t.botID == id {
			return true
		}
	}
	return false
}

// finishMsg marks a message that is still queued as done, with an optional
// note why nobody answered.
func (r *groupRunner) finishMsg(m *groupMsg, note string) {
	ctx := context.WithoutCancel(r.ctx)
	it, err := r.e.Store.Item(ctx, m.itemID)
	if err != nil || it.Status != domain.ItemQueued {
		return
	}
	it.Status = domain.ItemDone
	_ = r.e.Writer.Update(ctx, &it)
	if g, err := r.e.Store.Group(ctx, r.id); err == nil && note != "" {
		r.note(ctx, g, note)
	}
}

func (r *groupRunner) note(ctx context.Context, g domain.Group, text string) {
	sys := domain.Item{ThreadID: g.ThreadID, Kind: domain.KindSystem, Author: threads.SystemAuthor(), Status: domain.ItemDone,
		Text: &text, Data: domain.MustJSON(domain.SystemData{Level: "warning", Code: domain.Ptr("hop_limit")})}
	_ = r.e.Writer.Create(context.WithoutCancel(ctx), &sys)
}

// --- status ---

// GroupStatusOf is the live status of a group: idle, or the state of the
// member answering now.
func (e *Engine) GroupStatusOf(groupID string) domain.GroupStatus {
	e.mu.Lock()
	r := e.groups[groupID]
	e.mu.Unlock()
	st := domain.GroupStatus{State: domain.StateIdle}
	if r == nil {
		return st
	}
	r.mu.Lock()
	bot, waiting, queue := r.curBot, r.waiting, len(r.queue)
	r.mu.Unlock()
	st.QueueLength = queue
	if bot == "" {
		return st
	}
	st.BotID = domain.Ptr(bot)
	st.State = domain.StateThinking // queued for the member, not started yet
	if a := e.existingActor(actorKey(bot, groupID)); a != nil {
		bs := a.status()
		if bs.State != domain.StateIdle {
			st.State, st.Detail, st.Doing = bs.State, bs.Detail, bs.Doing
		}
		st.CurrentTurnID = bs.CurrentTurnID
	}
	if waiting > 0 {
		st.Detail = domain.Ptr(fmt.Sprintf("%d more to answer", waiting))
	}
	return st
}

// publishGroupStatus sends group.status when it changed.
func (e *Engine) publishGroupStatus(groupID string) {
	st := e.GroupStatusOf(groupID)
	e.mu.Lock()
	r := e.groups[groupID]
	e.mu.Unlock()
	if r == nil {
		return
	}
	r.mu.Lock()
	old := r.lastPub
	same := st.State == old.State && st.QueueLength == old.QueueLength && domain.Deref(st.BotID) == domain.Deref(old.BotID) &&
		domain.Deref(st.Detail) == domain.Deref(old.Detail) && domain.Deref(st.CurrentTurnID) == domain.Deref(old.CurrentTurnID)
	if !same {
		r.lastPub = st
	}
	r.mu.Unlock()
	if !same {
		e.Bus.Publish(events.TypeGroupStatus, map[string]any{"groupId": groupID, "status": st})
	}
}

func userData(it domain.Item) domain.UserMessageData {
	var d domain.UserMessageData
	_ = json.Unmarshal(it.Data, &d)
	return d
}
