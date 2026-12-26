package engine

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"

	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/runtime"
	"acorn/internal/threads"
)

// The session of a bot's chat: how full it is, compacting it, starting a
// fresh one, and what a change of the brain would do to it.

// Errors of the session operations.
var (
	ErrNothingToCompact = errors.New("there is nothing to compact yet")
	ErrAlreadyFresh     = errors.New("the session is fresh already")
	ErrCannotUndo       = errors.New("the fresh session is in use already")
)

const (
	contextPrefix = "bot_context:"
	// freshPrefix + bot id: the chat was started afresh (freshMark).
	freshPrefix = "fresh_session:"
	// contextEvery bounds how often clients hear of a growing session.
	contextEvery = 2 * time.Second
)

// --- how full it is ---

// contextStore keeps the last known size of each chat's session.
type contextStore struct {
	mu   sync.Mutex
	m    map[string]*domain.BotContext // nil value = known to be unknown
	sent map[string]time.Time
	late map[string]bool // changed since clients were told
}

// ContextOf is how full the session of a bot's chat is, nil when unknown.
func (e *Engine) ContextOf(ctx context.Context, botID string) *domain.BotContext {
	c := &e.contexts
	c.mu.Lock()
	v, ok := c.m[botID]
	c.mu.Unlock()
	if ok {
		return v
	}
	var got *domain.BotContext
	if s, err := e.Store.Setting(ctx, contextPrefix+botID); err == nil && s != "" {
		var b domain.BotContext
		if json.Unmarshal([]byte(s), &b) == nil && b.UsedTokens > 0 {
			got = &b
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if v, ok := c.m[botID]; ok {
		return v
	}
	c.m[botID] = got
	return got
}

// setContext records the size of a session (nil = not known any more).
func (e *Engine) setContext(ctx context.Context, botID string, v *domain.BotContext) {
	old := e.ContextOf(ctx, botID)
	if old == nil && v == nil || old != nil && v != nil && old.UsedTokens == v.UsedTokens && old.WindowTokens == v.WindowTokens {
		return
	}
	c := &e.contexts
	now := time.Now()
	c.mu.Lock()
	c.m[botID] = v
	c.late[botID] = true
	quiet := v != nil && old != nil && now.Sub(c.sent[botID]) < contextEvery
	if !quiet {
		c.sent[botID] = now
	}
	c.mu.Unlock()
	if !quiet {
		e.flushContext(ctx, botID)
	}
}

// flushContext stores the size and tells the clients, when it changed.
func (e *Engine) flushContext(ctx context.Context, botID string) {
	e.contexts.mu.Lock()
	late := e.contexts.late[botID]
	delete(e.contexts.late, botID)
	e.contexts.mu.Unlock()
	if !late {
		return
	}
	ctx = context.WithoutCancel(ctx)
	v := e.ContextOf(ctx, botID)
	if v == nil {
		_ = e.Store.DeleteSetting(ctx, contextPrefix+botID)
	} else {
		_ = e.Store.SetSetting(ctx, contextPrefix+botID, string(domain.MustJSON(v)))
	}
	e.Bus.Publish(events.TypeBotContext, map[string]any{"botId": botID, "context": v})
}

// windowUnknown keeps the size of a session but not the size of the model's
// context, after the model was changed.
func (e *Engine) windowUnknown(ctx context.Context, botID string) {
	if c := e.ContextOf(ctx, botID); c != nil && c.WindowTokens > 0 {
		e.setContext(ctx, botID, &domain.BotContext{UsedTokens: c.UsedTokens, At: c.At})
	}
}

// onContext takes what the runtime of the chat says about its session.
func (a *actor) onContext(ev runtime.Context) {
	if !a.isChat() {
		return
	}
	var v *domain.BotContext
	if ev.Tokens > 0 { // 0 = the agent does not know it now
		v = &domain.BotContext{UsedTokens: ev.Tokens, At: a.e.cfg.Now()}
		if ev.Window >= ev.Tokens {
			v.WindowTokens = ev.Window
		}
	}
	a.e.setContext(a.ctx, a.BotID, v)
}

// --- between turns ---

// control runs fn on the actor's goroutine between two turns, before
// anything that waits in the queue. It says false when the actor has
// stopped: nothing would run fn, and the caller must not promise it.
func (a *actor) control(fn func()) bool {
	a.mu.Lock()
	if a.drained || a.ctx.Err() != nil {
		a.mu.Unlock()
		return false
	}
	a.controls = append(a.controls, fn)
	a.mu.Unlock()
	a.poke()
	return true
}

// chatActor finds a bot with the actor of its chat; busy says that a turn runs.
func (e *Engine) chatActor(ctx context.Context, botID string) (domain.Bot, *actor, bool, error) {
	bot, err := e.Store.Bot(ctx, botID)
	if err != nil {
		return bot, nil, false, err
	}
	a := e.actorFor(domain.ChatSession(bot.ID))
	return bot, a, a.currentTurnID() != "", nil
}

// --- fresh session ---

// freshMark says from where on the chat belongs to its session, and what
// the session before it was, so that it can come back.
type freshMark struct {
	Seq      int64                   `json:"seq"`
	ItemID   string                  `json:"itemId"`
	Sessions []domain.RuntimeSession `json:"sessions,omitempty"`
	Context  *domain.BotContext      `json:"context,omitempty"`
	Before   *freshMark              `json:"before,omitempty"` // an earlier one, without its own Before
}

func (e *Engine) freshMark(ctx context.Context, botID string) *freshMark {
	v, err := e.Store.Setting(ctx, freshPrefix+botID)
	if err != nil || v == "" {
		return nil
	}
	var m freshMark
	if json.Unmarshal([]byte(v), &m) != nil {
		return nil
	}
	return &m
}

// freshSeq is the item after which the session of the bot's chat begins
// (0 = with the first one). In a turn of a group or a task, bot has the
// thread of that one.
func (e *Engine) freshSeq(ctx context.Context, bot domain.Bot) int64 {
	m := e.freshMark(ctx, bot.ID)
	if m == nil {
		return 0
	}
	if b, err := e.Store.Bot(ctx, bot.ID); err != nil || b.ThreadID != bot.ThreadID {
		return 0
	}
	return m.Seq
}

// messageKinds are the items people see as messages.
var messageKinds = []domain.ItemKind{domain.KindUserMessage, domain.KindAssistantMessage, domain.KindBotMessage, domain.KindRoutineRun}

// FreshSession gives a bot's chat an empty session. The bot keeps its
// memory, files and routines, and the messages stay in the thread. queued
// says that it waits for the running turn to end.
func (e *Engine) FreshSession(ctx context.Context, botID string) (queued bool, err error) {
	bot, a, busy, err := e.chatActor(ctx, botID)
	if err != nil {
		return false, err
	}
	if !busy {
		if n, err := e.Store.CountItems(ctx, bot.ThreadID, messageKinds, e.freshSeq(ctx, bot)); err == nil && n == 0 {
			return false, ErrAlreadyFresh
		}
	}
	res := make(chan error, 1)
	if !a.control(func() {
		err := a.fresh()
		if err != nil {
			e.Log.Error("engine: fresh session", "bot", botID, "err", err)
		}
		res <- err
	}) {
		return false, ErrStopped
	}
	if busy {
		return true, nil
	}
	select {
	case err := <-res:
		return false, err
	case <-a.done:
		return false, ErrStopped
	case <-ctx.Done():
		return false, ctx.Err()
	}
}

// fresh ends the session of the chat. The mark stands before the old session
// goes: without it, the next session would get the old messages again.
func (a *actor) fresh() error {
	e, ctx := a.e, a.ctx
	bot, err := e.Store.Bot(ctx, a.BotID)
	if err != nil {
		return err
	}
	old := e.freshMark(ctx, bot.ID)
	if old != nil {
		old.Before = nil
	}
	m := freshMark{Before: old, Context: e.ContextOf(ctx, bot.ID)}
	if m.Sessions, err = e.Store.ChatSessions(ctx, bot.ID); err != nil {
		return err
	}
	text := "Fresh session. " + bot.Name + " keeps its memory and files, but no longer has the messages above in mind."
	it := domain.Item{ThreadID: bot.ThreadID, Kind: domain.KindSystem, Author: threads.SystemAuthor(), Status: domain.ItemDone,
		Text: &text, Data: domain.MustJSON(domain.SystemData{Level: "info", Code: domain.Ptr("fresh_session")})}
	if err := e.Writer.Create(ctx, &it); err != nil {
		return err
	}
	m.Seq, m.ItemID = it.Seq, it.ID
	if err := e.Store.SetSetting(ctx, freshPrefix+bot.ID, string(domain.MustJSON(m))); err != nil {
		it.Status = domain.ItemCancelled // clients leave it out
		return errors.Join(err, e.Writer.Update(ctx, &it))
	}
	a.closeRuntime()
	for _, s := range m.Sessions {
		if err := e.Store.DeleteRuntimeSessions(ctx, bot.ID, s.Harness); err != nil {
			return errors.Join(err, a.undoFresh())
		}
	}
	e.takeBesideNotes(ctx, bot.ID) // they are in the thread above
	// What it read is not in the new session. search_history, its files
	// and its memory bring their own marks.
	e.Approvals.KeepMarks(ctx, domain.ChatSession(bot.ID), domain.BeforeFresh(bot.ID))
	if s := a.loadStandIn(ctx); s != nil {
		s.Seq = it.Seq // nothing above is to be handed over
		a.saveStandIn(ctx, s)
	}
	e.setContext(ctx, bot.ID, nil)
	return nil
}

// UndoFresh brings the session before the last FreshSession back, as long
// as the bot has not worked in the new one.
func (e *Engine) UndoFresh(ctx context.Context, botID string) error {
	bot, a, busy, err := e.chatActor(ctx, botID)
	if err != nil {
		return err
	}
	if busy || a.hasQueue() || e.freshMark(ctx, bot.ID) == nil {
		return ErrCannotUndo
	}
	res := make(chan error, 1)
	if !a.control(func() { res <- a.undoFresh() }) {
		return ErrStopped
	}
	select {
	case err := <-res:
		return err
	case <-a.done:
		return ErrStopped
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (a *actor) undoFresh() error {
	e, ctx := a.e, a.ctx
	m := e.freshMark(ctx, a.BotID)
	bot, err := e.Store.Bot(ctx, a.BotID)
	if err != nil {
		return err
	}
	if m == nil {
		return ErrCannotUndo
	}
	if n, err := e.Store.CountItems(ctx, bot.ThreadID, messageKinds, m.Seq); err != nil || n > 0 {
		return ErrCannotUndo
	}
	a.closeRuntime()
	e.Approvals.PassMarks(ctx, domain.BeforeFresh(bot.ID), domain.ChatSession(bot.ID), bot.ID)
	for _, s := range m.Sessions {
		_ = e.Store.PutRuntimeSession(ctx, s)
	}
	if m.Before != nil {
		_ = e.Store.SetSetting(ctx, freshPrefix+bot.ID, string(domain.MustJSON(m.Before)))
	} else {
		_ = e.Store.DeleteSetting(ctx, freshPrefix+bot.ID)
	}
	if it, err := e.Store.Item(ctx, m.ItemID); err == nil {
		it.Status = domain.ItemCancelled // clients leave it out
		_ = e.Writer.Update(ctx, &it)
	}
	e.setContext(ctx, bot.ID, m.Context)
	return nil
}

// freshNote tells a new session after a fresh start that there is more.
func (e *Engine) freshNote(ctx context.Context, bot domain.Bot) string {
	if e.freshSeq(ctx, bot) == 0 {
		return ""
	}
	return "[The user started a fresh session of this chat. What was said before it is not here on purpose. When the user refers to it, find it with search_history.]\n\n"
}

// lastSummary is the newest summary of a thread between two items. A
// compaction inside an agent may have none.
func (e *Engine) lastSummary(ctx context.Context, bot domain.Bot, after, before int64) string {
	items, err := e.Store.ItemsByKind(ctx, bot.ThreadID, []domain.ItemKind{domain.KindCompaction}, before, 10)
	if err != nil {
		return ""
	}
	for i := len(items) - 1; i >= 0 && items[i].Seq > after; i-- {
		if s := domain.Deref(items[i].Text); items[i].Status == domain.ItemDone && s != "" {
			return s
		}
	}
	return ""
}

// forgetSession removes what is kept about the sessions of a deleted bot. The
// mark of a fresh session stays for a bot that comes back from the trash;
// store.PurgeBot removes it with the rest.
func (e *Engine) forgetSession(ctx context.Context, botID string) {
	_ = e.Store.DeleteSetting(ctx, contextPrefix+botID)
	if all, err := e.Store.SettingsWithPrefix(ctx, standInPrefix+botID); err == nil {
		for k := range all {
			_ = e.Store.DeleteSetting(ctx, k)
		}
	}
	e.contexts.mu.Lock()
	delete(e.contexts.m, botID)
	delete(e.contexts.sent, botID)
	delete(e.contexts.late, botID)
	e.contexts.mu.Unlock()
}

// --- compact ---

// Compact makes a summary of the earlier part of a chat's session, so that
// there is room again. queued says that it waits for the running turn.
func (e *Engine) Compact(ctx context.Context, botID string) (queued bool, err error) {
	bot, a, busy, err := e.chatActor(ctx, botID)
	if err != nil {
		return false, err
	}
	if !busy {
		if n, err := e.Store.CountItems(ctx, bot.ThreadID, messageKinds, max(e.freshSeq(ctx, bot), e.compactedSeq(ctx, bot))); err == nil && n < 2 {
			return false, ErrNothingToCompact
		}
	}
	if !a.control(a.compact) {
		return false, ErrStopped
	}
	return busy, nil
}

// compactedSeq is the last compaction of a thread.
func (e *Engine) compactedSeq(ctx context.Context, bot domain.Bot) int64 {
	items, err := e.Store.ItemsByKind(ctx, bot.ThreadID, []domain.ItemKind{domain.KindCompaction}, 0, 1)
	if err != nil || len(items) == 0 || items[0].Status != domain.ItemDone {
		return 0
	}
	return items[0].Seq
}

// compactTimeout bounds a compaction the user asked for.
const compactTimeout = 5 * time.Minute

func (a *actor) compact() {
	e, ctx := a.e, a.ctx
	bot, err := e.Store.Bot(ctx, a.BotID)
	if err != nil {
		return
	}
	if s := a.loadStandIn(ctx); s != nil {
		bot.Brain = s.Brain
	}
	d := domain.CompactionData{Reason: "manual"}
	if c := e.ContextOf(ctx, bot.ID); c != nil {
		d.Before = c.UsedTokens
	}
	a.setState(domain.StateWorking, domain.Ptr("Compacting"))
	defer a.setState(domain.StateIdle, nil)
	it := domain.Item{ThreadID: bot.ThreadID, Kind: domain.KindCompaction, Author: threads.SystemAuthor(),
		Status: domain.ItemStreaming, Text: domain.Ptr(""), Data: domain.MustJSON(d)}
	if err := e.Writer.Create(ctx, &it); err != nil {
		return
	}
	cctx, cancel := context.WithTimeout(ctx, compactTimeout)
	defer cancel()
	summary, err := a.compactSession(cctx, bot, it.Seq)
	it.Status = domain.ItemDone
	if err != nil {
		if ctx.Err() != nil {
			return // the server stops; the item ends as cancelled at the next start
		}
		it.Status, d.Error = domain.ItemError, humanError(err)
		if errors.Is(err, runtime.ErrNothingToCompact) {
			d.Error = "There is too little in this session to compact."
		} else if errors.Is(err, context.DeadlineExceeded) {
			d.Error = "It took too long."
		}
	} else if c := e.ContextOf(ctx, bot.ID); c != nil && d.Before > 0 && c.UsedTokens < d.Before {
		d.After = c.UsedTokens
	}
	it.Text, it.Data = &summary, domain.MustJSON(d)
	_ = e.Writer.Update(ctx, &it)
	e.flushContext(ctx, bot.ID)
}

// compactSession compacts inside the session when the brain can. Otherwise
// the brain writes a summary, and a new session starts from it.
func (a *actor) compactSession(ctx context.Context, bot domain.Bot, seq int64) (string, error) {
	e := a.e
	if err := a.ensureRuntime(ctx, bot); err != nil {
		return "", &brainError{err: err, brain: bot.Brain}
	}
	if a.rtHolds {
		if c, ok := a.rt.(runtime.Compactor); ok {
			s, err := c.Compact(ctx)
			if err == nil || !errors.Is(err, runtime.ErrUnsupported) {
				return strings.TrimSpace(s), err
			}
		}
		s, err := a.rt.Summarize(ctx, SummaryInstructions)
		if s = strings.TrimSpace(s); err == nil && s != "" {
			a.endSession(ctx, bot)
			return s, nil
		}
		if err != nil && !errors.Is(err, runtime.ErrUnsupported) {
			return "", err
		}
	}
	// No live session holds the chat (an API brain after a restart), or it
	// cannot write a summary: use the transcript. The next session starts
	// from this summary and the latest messages.
	s := e.TranscriptSummary(ctx, bot)
	a.endSession(ctx, bot)
	return s, nil
}

func (a *actor) endSession(ctx context.Context, bot domain.Bot) {
	a.closeRuntime()
	_ = a.e.Store.DeleteRuntimeSessions(ctx, bot.ID, domain.HarnessKey(bot.Brain))
	a.e.setContext(ctx, bot.ID, nil)
}

// compaction shows that the runtime compacted its session in a turn.
func (h *turnHost) compaction(ctx context.Context, ev runtime.Compaction) {
	d := domain.CompactionData{Reason: "context_limit"}
	it := h.compacting
	if it != nil {
		_ = json.Unmarshal(it.Data, &d)
	} else {
		if ev.Status == "failed" && ev.Error == "" {
			return
		}
		if c := h.a.e.ContextOf(ctx, h.a.BotID); c != nil && h.a.isChat() {
			d.Before = c.UsedTokens
		}
		it = &domain.Item{ThreadID: h.bot.ThreadID, TurnID: &h.turnID, Kind: domain.KindCompaction, Author: threads.SystemAuthor(),
			Status: domain.ItemStreaming, Text: domain.Ptr("")}
	}
	switch ev.Status {
	case "completed":
		it.Status, it.Text = domain.ItemDone, &ev.Summary
	case "failed":
		it.Status, d.Error = domain.ItemError, ev.Error
	}
	it.Data = domain.MustJSON(d)
	if h.compacting == nil {
		_ = h.a.e.Writer.Create(ctx, it)
	} else {
		_ = h.a.e.Writer.Update(ctx, it)
	}
	h.compacting = it
	if ev.Status != "started" {
		h.compacting = nil
	}
}

// --- before a switch ---

// PreviewSwitch says what a change of a bot's brain does to its session.
func (e *Engine) PreviewSwitch(ctx context.Context, botID string, to domain.Brain) (domain.SwitchPreview, error) {
	var p domain.SwitchPreview
	bot, err := e.Store.Bot(ctx, botID)
	if err != nil {
		return p, err
	}
	now := bot.Brain
	if f := e.fallbackNow(ctx, bot.ID); f != nil {
		now = f.Brain
	}
	if to.SameHarness(now) || to.SameHarness(bot.Brain) {
		return p, nil // the session goes on with the other model
	}
	if p.Messages, err = e.Store.CountItems(ctx, bot.ThreadID, messageKinds, e.freshSeq(ctx, bot)); err != nil || p.Messages == 0 {
		return p, err
	}
	if h := e.buildHandoff(ctx, bot, 0); h != nil {
		p.Carried = min(len(h.Recent), p.Messages)
	}
	// Even when every message goes over, the steps between them (what was
	// read, run and found) do not.
	p.LosesContext = true
	if c := e.ContextOf(ctx, bot.ID); c != nil {
		p.ContextTokens = c.UsedTokens
	}
	if a := e.existingActor(domain.ChatSession(bot.ID)); a != nil {
		a.mu.Lock()
		p.LiveSummary = a.live
		a.mu.Unlock()
	}
	return p, nil
}
