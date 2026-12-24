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
	"acorn/internal/events"
	"acorn/internal/runtime"
	"acorn/internal/threads"
	"acorn/internal/usertz"
)

// The fallback brain. When a bot's own brain is out of quota, signed out or
// down, the turn goes on with another brain that the user chose for this
// (never one Acorn picks). The thread says when the fallback takes over and
// when the bot's own brain is back.

const (
	// outPrefix + harness + "|" + model: this brain cannot work for now.
	outPrefix = "brain_out:"
	// standInPrefix + actor key: this session runs on a fallback.
	standInPrefix = "fallback_state:"
	// retryDown and retryLimit are how long a brain is left alone when
	// nobody said when it works again.
	retryDown  = 10 * time.Minute
	retryLimit = 30 * time.Minute
)

// brainOut is a brain that could not work.
type brainOut struct {
	Cause string    `json:"cause"`
	Until time.Time `json:"until"`
	// Known: Until is a time somebody gave, not Acorn's own guess.
	Known bool `json:"known"`
}

// standIn is a session that runs on a fallback brain.
type standIn struct {
	Primary domain.Brain `json:"primary"`
	Brain   domain.Brain `json:"brain"`
	Cause   string       `json:"cause"`
	Until   *time.Time   `json:"until,omitempty"`
	// Seq is the last item of the thread that the session of Primary knows.
	Seq int64 `json:"seq"`
}

// fallbackCauses are the causes another brain can help with. For the ones
// with true it has to be another agent or provider.
var fallbackCauses = map[string]bool{
	domain.CauseLimit: false, domain.CauseSignedOut: true, domain.CauseKey: true, domain.CauseNotInstalled: true, domain.CauseDown: true,
}

func outKey(b domain.Brain, cause string) string {
	k := outPrefix + domain.HarnessKey(b) + "|"
	if cause == domain.CauseLimit {
		k += b.Model // another model of the same plan may still work
	}
	return k
}

func (e *Engine) markOut(ctx context.Context, b domain.Brain, f failure) brainOut {
	o := brainOut{Cause: f.cause, Until: f.resetsAt, Known: !f.resetsAt.IsZero()}
	if !o.Known {
		o.Until = e.cfg.Now().Add(retryDown)
		if f.cause == domain.CauseLimit {
			o.Until = e.cfg.Now().Add(retryLimit)
		}
	}
	_ = e.Store.SetSetting(ctx, outKey(b, f.cause), string(domain.MustJSON(o)))
	return o
}

// outNow says whether a brain is known not to work now.
func (e *Engine) outNow(ctx context.Context, b domain.Brain) (brainOut, bool) {
	for _, k := range []string{outKey(b, domain.CauseLimit), outKey(b, "")} {
		v, err := e.Store.Setting(ctx, k)
		if err != nil || v == "" {
			continue
		}
		var o brainOut
		if json.Unmarshal([]byte(v), &o) == nil && o.Until.After(e.cfg.Now()) {
			return o, true
		}
		_ = e.Store.DeleteSetting(ctx, k)
	}
	return brainOut{}, false
}

// BrainBack forgets that an agent or provider did not work (the user signed
// in, or changed the key). kind is "acp" or "api".
func (e *Engine) BrainBack(ctx context.Context, kind, id string) {
	b := domain.Brain{Kind: kind, AgentID: id}
	if kind == "api" {
		b = domain.Brain{Kind: kind, Provider: id}
	}
	all, err := e.Store.SettingsWithPrefix(ctx, outPrefix+domain.HarnessKey(b)+"|")
	if err != nil {
		return
	}
	for k, v := range all {
		var o brainOut
		if json.Unmarshal([]byte(v), &o) == nil && kind == "acp" && o.Cause == domain.CauseLimit {
			continue // signing in does not end a limit
		}
		_ = e.Store.DeleteSetting(ctx, k)
	}
}

// fallbackOf is the brain the user chose to stand in for the bot's own one.
func (e *Engine) fallbackOf(ctx context.Context, bot domain.Bot) *domain.Brain {
	mode := domain.FallbackDefault
	if bot.Fallback != nil {
		mode = bot.Fallback.Mode
	}
	switch mode {
	case domain.FallbackOff:
		return nil
	case domain.FallbackOwn:
		return bot.Fallback.Brain
	}
	return e.TurnSettings(ctx).Fallback
}

// usableFallback checks the fallback for a primary brain that fails with
// cause. note says why there is none, when the user set one.
func (e *Engine) usableFallback(ctx context.Context, bot domain.Bot, primary domain.Brain, cause string) (fb domain.Brain, ok bool, note string) {
	other, helps := fallbackCauses[cause]
	p := e.fallbackOf(ctx, bot)
	if !helps || p == nil || brainEqual(*p, primary) || other && p.SameHarness(primary) {
		return fb, false, ""
	}
	name := e.brainName(ctx, *p)
	if !e.CanRun(*p) || e.cfg.BrainReady != nil && !e.cfg.BrainReady(ctx, *p) {
		return fb, false, "The fallback brain " + name + " is not set up either."
	}
	if o, out := e.outNow(ctx, *p); out {
		return fb, false, "The fallback brain " + name + " is no help: it " + causeWords(o.Cause) + "."
	}
	return *p, true, ""
}

func causeWords(cause string) string {
	switch cause {
	case domain.CauseLimit:
		return "has reached its limit"
	case domain.CauseSignedOut:
		return "is signed out"
	case domain.CauseKey:
		return "has no working API key"
	case domain.CauseNotInstalled:
		return "is not installed"
	}
	return "does not answer"
}

// --- which session runs on a fallback ---

func (a *actor) keepsStandIn() bool { return a.beside == "" && a.taskID == "" && a.side == "" }

func (a *actor) loadStandIn(ctx context.Context) *standIn {
	if !a.keepsStandIn() {
		return a.standIn
	}
	v, err := a.e.Store.Setting(ctx, standInPrefix+a.key)
	if err != nil || v == "" {
		return nil
	}
	var s standIn
	if json.Unmarshal([]byte(v), &s) != nil {
		return nil
	}
	return &s
}

func (a *actor) saveStandIn(ctx context.Context, s *standIn) {
	a.standIn = s
	if !a.keepsStandIn() {
		return
	}
	if s == nil {
		_ = a.e.Store.DeleteSetting(ctx, standInPrefix+a.key)
	} else {
		_ = a.e.Store.SetSetting(ctx, standInPrefix+a.key, string(domain.MustJSON(s)))
	}
	if a.isChat() {
		if b, err := a.e.Store.Bot(ctx, a.botID); err == nil {
			a.e.Decorate(&b)
			a.e.Bus.Publish(events.TypeBotUpdated, b)
		}
	}
}

// fallbackNow is what the bot list shows.
func (e *Engine) fallbackNow(ctx context.Context, botID string) *domain.FallbackNow {
	v, err := e.Store.Setting(ctx, standInPrefix+botID)
	if err != nil || v == "" {
		return nil
	}
	var s standIn
	if json.Unmarshal([]byte(v), &s) != nil {
		return nil
	}
	return &domain.FallbackNow{Brain: s.Brain, Cause: s.Cause, Until: s.Until}
}

// isChat: this is the session of the bot's own chat.
func (a *actor) isChat() bool {
	return a.groupID == "" && a.beside == "" && a.taskID == "" && a.side == ""
}

// chooseBrain decides at the start of a turn whether bot.Brain or its
// fallback does it, and writes in the thread when that changes.
func (a *actor) chooseBrain(ctx context.Context, bot *domain.Bot, turnID string, in *input) {
	e := a.e
	primary := bot.Brain
	s := a.loadStandIn(ctx)
	if s != nil && !s.Primary.SameHarness(primary) {
		a.dropStandInSession(ctx, s, primary)
		a.saveStandIn(ctx, nil)
		s = nil
	}
	if o, out := e.outNow(ctx, primary); out && !isSlashCommand(*bot, in) {
		if fb, ok, _ := e.usableFallback(ctx, *bot, primary, o.Cause); ok {
			bot.Brain = fb
			if s == nil || !brainEqual(s.Brain, fb) {
				a.standInStarts(ctx, *bot, turnID, primary, fb, o, s, a.seqBefore(ctx, *bot, in))
			}
			return
		}
	}
	if s == nil {
		return
	}
	// The bot's own brain is tried again.
	a.saveStandIn(ctx, nil)
	a.dropStandInSession(ctx, s, primary)
	if !s.Primary.SameHarness(s.Brain) {
		in.gap = s.Seq
	}
	in.groupFresh = true
	text := "Back on " + e.brainName(ctx, primary) + "."
	it := domain.Item{ThreadID: bot.ThreadID, TurnID: &turnID, Kind: domain.KindHandoff, Author: threads.SystemAuthor(), Status: domain.ItemDone,
		Text: &text, Data: domain.MustJSON(domain.HandoffData{FromBrain: s.Brain, ToBrain: primary, Mode: domain.HandoffFallbackEnd})}
	_ = e.Writer.Create(ctx, &it)
}

// dropStandInSession forgets the session of a fallback, unless keep uses
// the same one. A later fallback starts from the thread again.
func (a *actor) dropStandInSession(ctx context.Context, s *standIn, keep domain.Brain) {
	if s.Brain.SameHarness(keep) || s.Brain.SameHarness(s.Primary) {
		return
	}
	if a.rt != nil && a.rtBrain.SameHarness(s.Brain) {
		a.closeRuntime()
	}
	_ = a.e.Store.DeleteRuntimeSessions(ctx, a.botID, domain.HarnessKey(s.Brain)+groupSuffix(a.groupID)+taskSuffix(a.taskID))
}

// standInStarts records that a fallback works for primary and says so in
// the thread: why, for how long, and whether it costs money.
func (a *actor) standInStarts(ctx context.Context, bot domain.Bot, turnID string, primary, fb domain.Brain, o brainOut, old *standIn, seq int64) {
	e := a.e
	s := standIn{Primary: primary, Brain: fb, Cause: o.Cause, Seq: seq}
	if old != nil {
		s.Seq = old.Seq
		a.dropStandInSession(ctx, old, fb)
	}
	d := domain.HandoffData{FromBrain: primary, ToBrain: fb, Mode: domain.HandoffFallback, Cause: o.Cause, Paid: fb.Kind == "api"}
	text := fmt.Sprintf("%s %s. %s goes on with %s", e.sourceOf(ctx, primary).Name, causeWords(o.Cause), bot.Name, e.brainName(ctx, fb))
	if o.Known {
		until := o.Until
		s.Until, d.Until = &until, &until
		text += " until " + clockWords(e.cfg.Now(), until, usertz.Location(ctx, e.Store))
	}
	if d.Paid {
		text += ". This brain is paid per use"
	}
	text += "."
	a.saveStandIn(ctx, &s)
	it := domain.Item{ThreadID: bot.ThreadID, TurnID: &turnID, Kind: domain.KindHandoff, Author: threads.SystemAuthor(), Status: domain.ItemDone,
		Text: &text, Data: domain.MustJSON(d)}
	_ = e.Writer.Create(context.WithoutCancel(ctx), &it)
}

// promptOrFallback runs the prompt of a turn. When the bot's own brain
// cannot do it, the turn goes on with the fallback: bot.Brain is then the
// brain that ended it.
func (a *actor) promptOrFallback(ctx context.Context, bot *domain.Bot, in *input, t *turnState) (runtime.TurnResult, error) {
	e := a.e
	res, err := a.prompt(ctx, *bot, in, t)
	if err == nil || ctx.Err() != nil || errors.Is(err, context.Canceled) || a.stopped(t) || isSlashCommand(*bot, in) {
		return res, err
	}
	f := e.classify(ctx, err, bot.Brain)
	if _, helps := fallbackCauses[f.cause]; !helps {
		return res, err
	}
	o := e.markOut(ctx, bot.Brain, f)
	if s := a.loadStandIn(ctx); s != nil && brainEqual(s.Brain, bot.Brain) {
		t.fallbackNote = "This was the fallback brain."
		return res, err
	}
	primary := bot.Brain
	fb, ok, note := e.usableFallback(ctx, *bot, primary, f.cause)
	if !ok {
		t.fallbackNote = note
		return res, err
	}
	// The same turn goes on with the other brain. It gets the thread up to
	// now and the list of what already ran.
	t.host.handOver(func(u runtime.Usage) { a.recordUsage(ctx, *bot, t.id, in.routine, u) }, fb)
	a.closeRuntime()
	seq := a.seqBefore(ctx, *bot, in)
	bot.Brain = fb
	_ = e.Store.SetTurnBrain(ctx, t.id, fb)
	a.standInStarts(ctx, *bot, t.id, primary, fb, o, nil, seq)
	turns := []string{t.id}
	if in.again != nil {
		turns = append(slices.Clone(in.again.Turns), t.id)
	}
	if in.again != nil || e.workOf(ctx, bot.ThreadID, turns).any {
		c := continuation{Turns: turns, Why: "the brain that worked on it could not go on; you take over", By: byFallback}
		if in.again != nil {
			c.Item, c.Auto = in.again.Item, in.again.Auto
		}
		in.again = &c
	}
	in.groupFresh = true
	res, err = a.prompt(ctx, *bot, in, t)
	if err != nil && ctx.Err() == nil {
		if f := e.classify(ctx, err, fb); f.cause != domain.CauseUnknown {
			if _, helps := fallbackCauses[f.cause]; helps {
				e.markOut(ctx, fb, f)
			}
		}
		t.fallbackNote = e.sourceOf(ctx, primary).Name + " " + causeWords(o.Cause) + ", and the fallback brain failed as well."
	}
	return res, err
}

// seqBefore is the last item the session of the bot's own brain knows for
// sure when the input in comes.
func (a *actor) seqBefore(ctx context.Context, bot domain.Bot, in *input) int64 {
	if in.seq > 0 && in.again == nil {
		return in.seq - 1
	}
	n, _ := a.e.Store.LastSeq(ctx, bot.ThreadID)
	return n
}

// switchFromStandIn handles a change of the brain by hand while a fallback
// works. It returns true when nothing else is to be done.
func (a *actor) switchFromStandIn(ctx context.Context, bot domain.Bot, sw *switchReq) bool {
	s := a.loadStandIn(ctx)
	if s == nil || s.Brain.SameHarness(s.Primary) {
		a.saveStandInIf(ctx, s)
		return false
	}
	switch {
	case sw.to.SameHarness(s.Brain):
		// The user stays with the fallback: its session goes on as it is.
		_ = a.e.Store.DeleteRuntimeSessions(ctx, bot.ID, domain.HarnessKey(s.Primary))
		if rs, err := a.e.Store.RuntimeSession(ctx, bot.ID, domain.HarnessKey(sw.to)); err == nil {
			rs.Brain = sw.to
			_ = a.e.Store.PutRuntimeSession(ctx, rs)
		}
		a.saveStandIn(ctx, nil)
	case sw.to.SameHarness(s.Primary):
		// Another model of the bot's own agent. Its session still exists; the
		// next turn goes back to it and hands over what it missed.
	default:
		a.saveStandIn(ctx, nil)
		return false
	}
	a.writeHandoff(ctx, bot, sw, domain.HandoffNative, "Switched to "+BrainLabel(sw.to))
	return true
}

// saveStandInIf ends a fallback inside one agent; the switch goes on as usual.
func (a *actor) saveStandInIf(ctx context.Context, s *standIn) {
	if s != nil {
		a.saveStandIn(ctx, nil)
	}
}

func (a *actor) stopped(t *turnState) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return t.cancelled
}

// handOver ends what the first brain left open in the turn, so that a second
// one can go on: its use of tokens is recorded, and its tool calls keep
// their ids to themselves.
func (h *turnHost) handOver(record func(runtime.Usage), to domain.Brain) {
	h.finish(false)
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.rusage != nil {
		record(*h.rusage)
		h.rusage = nil
	}
	tools := make(map[string]*domain.Item, len(h.tools))
	for i, id := range h.toolOrder {
		tools["earlier:"+id] = h.tools[id]
		h.toolOrder[i] = "earlier:" + id
	}
	h.tools, h.plan = tools, nil
	h.bot.Brain = to
}

// gapText is what the session of the bot's own brain missed while a
// fallback answered.
func (e *Engine) gapText(ctx context.Context, bot domain.Bot, after, before int64) string {
	items, err := e.itemsSeen(ctx, bot.ID, bot.ThreadID, handoffKinds, before, e.cfg.RecentMessages+20)
	if err != nil {
		return ""
	}
	var lines []string
	budget := handoffCharBudget / 2
	cut := false
	for i := len(items) - 1; i >= 0; i-- {
		it := items[i]
		if it.Seq <= after || it.Kind == domain.KindCompaction || it.Status == domain.ItemQueued || it.Status == domain.ItemCancelled {
			continue
		}
		t, ok := handoffTurn(bot, it)
		if !ok {
			continue
		}
		l := t.Author + ": " + t.Text + "\n"
		if budget -= len(l); budget < 0 || len(lines) >= e.cfg.RecentMessages {
			cut = true
			break
		}
		lines = append(lines, l)
	}
	if len(lines) == 0 {
		return ""
	}
	slices.Reverse(lines)
	var b strings.Builder
	b.WriteString("[While your brain was not available, another brain answered as you in this chat. You do not remember it, so here is what was said:\n")
	if cut {
		b.WriteString("(The start is left out; read_history has it.)\n")
	}
	b.WriteString(strings.Join(lines, ""))
	b.WriteString("End of what you missed.]\n\n")
	return b.String()
}

// clockWords says when t is: the time alone today, else with the day. When
// the user's time zone is not known, it says that the time is UTC.
func clockWords(now, t time.Time, loc *time.Location) string {
	now, t = now.In(loc), t.In(loc)
	layout := "Mon 2 Jan 15:04"
	if now.YearDay() == t.YearDay() && now.Year() == t.Year() {
		layout = "15:04"
	}
	if loc == time.UTC {
		layout += " UTC"
	}
	return t.Format(layout)
}
