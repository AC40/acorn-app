package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"

	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/threads"
)

// groupMsg is a user message waiting in a group.
type groupMsg struct {
	message

	// direct is a turn for one member (botID) that no message asked for: it
	// reads the results of its background tasks.
	botID  string
	direct *input
	// rest is what a restart left of the round of this message.
	rest *round
}

// roundPrefix keeps, for each group, who still has to answer in the round that
// runs. After a restart the round goes on with them.
const roundPrefix = "group.round."

// round is how far the answers to one message are.
type round struct {
	ItemID     string        `json:"itemId"`
	Queue      []groupTarget `json:"queue"`
	Answered   []string      `json:"answered"`
	Routed     int           `json:"routed"` // members the message was given to: by the user, or by the lead
	BotReplies int           `json:"botReplies"`
	paused     bool          // the thread says that the bots talk too much
}

// restoreRounds goes on with the rounds that the stop of the server cut off.
// The member who was answering has its own way back (goOnAfterRestart).
func (e *Engine) restoreRounds(ctx context.Context) {
	saved, _ := e.Store.SettingsWithPrefix(ctx, roundPrefix)
	for key, v := range saved {
		var s round
		id := strings.TrimPrefix(key, roundPrefix)
		it, err := domain.Item{}, json.Unmarshal([]byte(v), &s)
		if err == nil {
			it, err = e.Store.Item(ctx, s.ItemID)
		}
		if err == nil {
			_, err = e.Store.Group(ctx, id)
		}
		if err != nil {
			e.dropState(ctx, key)
			continue
		}
		e.groupRunnerFor(id).enqueue(&groupMsg{message: userMessage(it), rest: &s})
	}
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
	curTurn   func() // stops its turn, also one that waits or has not begun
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
	ctx, cancel := context.WithCancel(e.ctx)
	r := &groupRunner{e: e, id: groupID, ctx: ctx, quit: cancel, wake: make(chan struct{}, 1), done: make(chan struct{})}
	if e.ctx.Err() != nil { // the message waits in the store
		close(r.done)
		return r
	}
	e.groups[groupID] = r
	e.wg.Go(r.run)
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
	stop := r.curTurn
	r.mu.Unlock()
	if stop != nil {
		stop()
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
			r.answer(m)
			r.mu.Lock()
			r.curMsg, r.curBot, r.curTurn, r.waiting = nil, "", nil, 0
			r.mu.Unlock()
			r.e.publishGroupStatus(r.id)
			if g, err := r.e.Store.Group(r.ctx, r.id); err == nil {
				g.Status = r.e.GroupStatusOf(r.id)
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

// answer runs the round of one user message: the routed members answer one
// after the other; what a member's answer asks of other members (@handle)
// adds them.
func (r *groupRunner) answer(m *groupMsg) {
	e, ctx := r.e, r.ctx
	g, err := e.Store.Group(ctx, r.id)
	if err != nil {
		return
	}
	if m.direct != nil {
		if g.Has(m.botID) {
			r.memberTurn(m.botID, m.direct, 0)
		}
		return
	}
	rd := m.rest
	if rd == nil {
		rd = &round{ItemID: m.itemID, Queue: e.route(ctx, g, m)}
		rd.Routed = len(rd.Queue)
	}
	if len(rd.Queue) == 0 {
		r.finishMsg(m, "This group has no bots. Add one in the group's settings.")
		return
	}
	mentions := e.outsideMentions(ctx, g, m.mentions)
	for len(rd.Queue) > 0 {
		t := rd.Queue[0]
		rd.Queue = rd.Queue[1:]
		if cur, err := e.Store.Group(ctx, r.id); ctx.Err() != nil {
			return // the rest goes on after the restart
		} else if err != nil || !cur.Has(t.BotID) {
			continue // the member left meanwhile
		}
		in := &input{kind: domain.TurnByGroup, message: m.message, groupID: r.id, groupReason: t.Reason, groupBy: t.By}
		in.mentions = mentions
		if t.Reason == reasonLead {
			in.groupHandoffs = g.MaxAnswers - 1
		}
		rd.Answered = append(rd.Answered, t.BotID) // also when it is this turn that a restart cuts off
		r.save(rd)
		out, ended := r.memberTurn(t.BotID, in, len(rd.Queue))
		if ctx.Err() != nil {
			return
		}
		if !ended {
			break
		}
		m.seq = in.seq // the first turn moves a message that waited to the end
		if out.end == turnCompleted {
			r.passOn(rd, g, t, out.final)
		}
	}
	rd.Queue = nil
	r.save(rd)
	// A message nobody started (all members left, or stopped before the
	// first turn) must not stay queued.
	r.finishMsg(m, "")
}

// save keeps what is left of a round for a restart.
func (r *groupRunner) save(rd *round) {
	if len(rd.Queue) == 0 {
		r.e.dropState(context.WithoutCancel(r.ctx), roundPrefix+r.id)
		return
	}
	r.e.saveState(r.ctx, roundPrefix+r.id, rd)
}

// memberTurn runs one turn of a member and waits for its end. ended is false
// when the user stopped the round before it, or the group ends.
func (r *groupRunner) memberTurn(botID string, in *input, waiting int) (out turnOutcome, ended bool) {
	in.done = make(chan turnOutcome, 1)
	a := r.e.actorFor(domain.GroupSession(botID, r.id))
	r.mu.Lock()
	if r.cancelled {
		r.mu.Unlock()
		return out, false
	}
	r.curBot, r.waiting = botID, waiting
	r.curTurn = func() { a.cancelInput(in) }
	r.mu.Unlock()
	a.enqueue(in)
	select {
	case out = <-in.done:
		return out, true
	case <-r.ctx.Done():
		return out, false
	}
}

// passOn gives the turn to the members that an answer names.
func (r *groupRunner) passOn(rd *round, g domain.Group, t groupTarget, answer string) {
	e := r.e
	named, _ := memberRefs(answer, e.memberBots(r.ctx, g))
	for _, id := range named {
		if id == t.BotID || slices.ContainsFunc(rd.Queue, func(q groupTarget) bool { return q.BotID == id }) {
			continue
		}
		if t.Reason == reasonLead {
			// The lead routes a plain message: up to maxAnswers in all.
			if rd.Routed < g.MaxAnswers && !slices.Contains(rd.Answered, id) {
				rd.Routed++
				rd.Queue = append(rd.Queue, groupTarget{BotID: id, Reason: reasonHandoff, By: t.BotID})
			}
			continue
		}
		// Members asking each other: a loop guard per user message and
		// the bot-pair guard (D15).
		if rd.BotReplies >= hopLimit || !e.pairs.allow(t.BotID, id, e.cfg.Now()) {
			if !rd.paused {
				rd.paused = true
				r.note(g, "hop_limit", "Bot conversation paused: too many messages between bots for one message. Write to the group to continue.")
			}
			continue
		}
		rd.BotReplies++
		rd.Queue = append(rd.Queue, groupTarget{BotID: id, Reason: reasonBotMention, By: t.BotID})
	}
}

// outsideMentions leaves out the mentions that only say who answers: members
// of the group are routing, not context.
func (e *Engine) outsideMentions(ctx context.Context, g domain.Group, in []domain.Mention) []domain.Mention {
	var out []domain.Mention
	for _, x := range in {
		if x.Kind == domain.MentionBot {
			if everyoneWords[x.ID] {
				continue
			}
			if b, err := e.Store.Bot(ctx, x.ID); err == nil && g.Has(b.ID) {
				continue
			}
		}
		out = append(out, x)
	}
	return out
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
		r.note(g, "", note)
	}
}

func (r *groupRunner) note(g domain.Group, code, text string) {
	sys := domain.Item{ThreadID: g.ThreadID, Kind: domain.KindSystem, Author: threads.SystemAuthor(), Status: domain.ItemDone,
		Text: &text, Data: domain.MustJSON(domain.SystemData{Level: "warning", Code: domain.StrPtr(code)})}
	_ = r.e.Writer.Create(context.WithoutCancel(r.ctx), &sys)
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
	if a := e.existingActor(domain.GroupSession(bot, groupID)); a != nil {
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
	same := reflect.DeepEqual(st, r.lastPub)
	if !same {
		r.lastPub = st
	}
	r.mu.Unlock()
	if !same {
		e.Bus.Publish(events.TypeGroupStatus, map[string]any{"groupId": groupID, "status": st})
	}
}
