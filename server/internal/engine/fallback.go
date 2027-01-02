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

const (
	outPrefix     = "brain_out:"
	standInPrefix = "fallback_state:"
	retryDown     = 10 * time.Minute
	retryLimit    = 30 * time.Minute
)

type brainOut struct {
	Cause string    `json:"cause"`
	Until time.Time `json:"until"`
	Known bool      `json:"known"`
}

type standIn struct {
	Primary domain.Brain `json:"primary"`
	Brain   domain.Brain `json:"brain"`
	Cause   string       `json:"cause"`
	Until   *time.Time   `json:"until,omitempty"`
	Seq     int64        `json:"seq"`
}

var fallbackCauses = map[string]bool{
	domain.CauseLimit: false, domain.CauseModel: false, domain.CauseSignedOut: true, domain.CauseKey: true, domain.CauseNotInstalled: true, domain.CauseDown: true,
	domain.CauseSpending: true,
}

func outKey(b domain.Brain, cause string) string {
	k := outPrefix + domain.HarnessKey(b) + "|"
	if cause == domain.CauseLimit || cause == domain.CauseModel {
		k += b.Model
	}
	return k
}

func outKeyOfBot(b domain.Brain, botID string) string { return outKey(b, "") + "bot:" + botID }

func (e *Engine) markOut(ctx context.Context, botID string, b domain.Brain, f failure) brainOut {
	o := brainOut{Cause: f.cause, Until: f.resetsAt, Known: !f.resetsAt.IsZero()}
	if !o.Known {
		o.Until = e.cfg.Now().Add(retryDown)
		if f.cause == domain.CauseLimit {
			o.Until = e.cfg.Now().Add(retryLimit)
		}
	}
	key := outKey(b, f.cause)
	if f.ofOnlyABot {
		key = outKeyOfBot(b, botID)
	}
	e.saveState(ctx, key, o)
	return o
}

func (e *Engine) outNow(ctx context.Context, botID string, b domain.Brain) (brainOut, bool) {
	for _, k := range []string{outKey(b, domain.CauseLimit), outKey(b, ""), outKeyOfBot(b, botID)} {
		o, ok := loadState[brainOut](ctx, e, k)
		if !ok {
			continue
		}
		if o.Until.After(e.cfg.Now()) {
			return o, true
		}
		e.dropState(ctx, k)
	}
	return brainOut{}, false
}

func (e *Engine) BrainBack(ctx context.Context, b domain.Brain) {
	all, err := e.Store.SettingsWithPrefix(ctx, outPrefix+domain.HarnessKey(b)+"|")
	if err != nil {
		return
	}
	for k, v := range all {
		var o brainOut
		if json.Unmarshal([]byte(v), &o) == nil && b.Kind == runtime.BrainACP && o.Cause == domain.CauseLimit {
			continue
		}
		e.dropState(ctx, k)
	}
}

func (e *Engine) FallbackOf(ctx context.Context, bot domain.Bot) *domain.Brain {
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

func (e *Engine) usableFallback(ctx context.Context, bot domain.Bot, primary domain.Brain, cause string) (fb domain.Brain, ok bool, note string) {
	other, helps := fallbackCauses[cause]
	p := e.FallbackOf(ctx, bot)
	if !helps || p == nil || brainEqual(*p, primary) || other && p.SameHarness(primary) {
		return fb, false, ""
	}
	if cause == domain.CauseSpending && p.Kind != runtime.BrainACP {
		return fb, false, ""
	}
	name := e.brainName(ctx, *p)
	if !e.CanRun(*p) || e.cfg.BrainReady != nil && !e.cfg.BrainReady(ctx, *p) {
		return fb, false, "The fallback brain " + name + " is not set up either."
	}
	if o, out := e.outNow(ctx, bot.ID, *p); out {
		return fb, false, "The fallback brain " + name + " is no help: it " + causeWords(o.Cause) + "."
	}
	if e.overLimit(ctx, bot.ID, *p) != nil {
		return fb, false, "The fallback brain " + name + " is no help: it is paid per use, and the spending limit is reached."
	}
	return *p, true, ""
}

func (e *Engine) whyOut(ctx context.Context, b domain.Brain, cause string) string {
	if cause == domain.CauseSpending {
		return "The spending limit is reached"
	}
	return e.sourceOf(ctx, b).Name + " " + causeWords(cause)
}

func (e *Engine) bothFailed(ctx context.Context, own domain.Brain, cause string) string {
	return e.whyOut(ctx, own, cause) + ", and the fallback brain failed as well."
}

func (e *Engine) fallbackFault(ctx context.Context, bot domain.Bot, t *turnState) string {
	if o, out := e.brainOut(ctx, bot, t.own); out && !brainEqual(bot.Brain, t.own) {
		return e.bothFailed(ctx, t.own, o.Cause)
	}
	return t.fallbackNote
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
	case domain.CauseModel:
		return "no longer offers this model"
	}
	return "does not answer"
}

func (a *actor) keepsStandIn() bool {
	return a.Kind == domain.SessionChat || a.Kind == domain.SessionGroup
}

func (a *actor) loadStandIn(ctx context.Context) *standIn {
	if !a.keepsStandIn() {
		return a.standIn
	}
	if s, ok := loadState[standIn](ctx, a.e, standInPrefix+a.String()); ok {
		return &s
	}
	return nil
}

func (a *actor) saveStandIn(ctx context.Context, s *standIn) {
	a.standIn = s
	if !a.keepsStandIn() {
		return
	}
	if s == nil {
		a.e.dropState(ctx, standInPrefix+a.String())
	} else {
		a.e.saveState(ctx, standInPrefix+a.String(), s)
	}
	if a.isChat() {
		if b, err := a.e.Store.Bot(ctx, a.BotID); err == nil {
			a.e.Decorate(&b)
			a.e.Bus.Publish(events.TypeBotUpdated, b)
		}
	}
}

func (e *Engine) fallbackNow(ctx context.Context, botID string) *domain.FallbackNow {
	s, ok := loadState[standIn](ctx, e, standInPrefix+botID)
	if !ok {
		return nil
	}
	return &domain.FallbackNow{Brain: s.Brain, Cause: s.Cause, Until: s.Until}
}

func (a *actor) chooseBrain(ctx context.Context, bot *domain.Bot, turnID string, in *input) {
	e := a.e
	primary := bot.Brain
	s := a.loadStandIn(ctx)
	if s != nil && !s.Primary.SameHarness(primary) {
		a.dropStandInSession(ctx, s, primary)
		a.saveStandIn(ctx, nil)
		s = nil
	}
	if o, out := e.brainOut(ctx, *bot, primary); out && !isSlashCommand(*bot, in) {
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

func (a *actor) dropStandInSession(ctx context.Context, s *standIn, keep domain.Brain) {
	if s.Brain.SameHarness(keep) || s.Brain.SameHarness(s.Primary) {
		return
	}
	if a.rt != nil && a.rtBrain.SameHarness(s.Brain) {
		a.closeRuntime()
	}
	_ = a.e.Store.DeleteRuntimeSessions(ctx, a.BotID, a.storedAs(s.Brain))
}

func (a *actor) standInStarts(ctx context.Context, bot domain.Bot, turnID string, primary, fb domain.Brain, o brainOut, old *standIn, seq int64) {
	e := a.e
	s := standIn{Primary: primary, Brain: fb, Cause: o.Cause, Seq: seq}
	if old != nil {
		s.Seq = old.Seq
		a.dropStandInSession(ctx, old, fb)
	}
	d := domain.HandoffData{FromBrain: primary, ToBrain: fb, Mode: domain.HandoffFallback, Cause: o.Cause, Paid: fb.Kind == runtime.BrainAPI}
	text := fmt.Sprintf("%s. %s goes on with %s", e.whyOut(ctx, primary, o.Cause), bot.Name, e.brainName(ctx, fb))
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

func (a *actor) promptOrFallback(ctx context.Context, bot *domain.Bot, in *input, t *turnState) (runtime.TurnResult, error) {
	e := a.e
	var res runtime.TurnResult
	err := e.overLimit(ctx, bot.ID, bot.Brain)
	if err == nil {
		res, err = a.prompt(ctx, *bot, in, t)
	}
	if err == nil || ctx.Err() != nil || errors.Is(err, context.Canceled) || a.stopped(t) || isSlashCommand(*bot, in) {
		return res, err
	}
	f := e.classify(ctx, err, bot.Brain)
	if _, helps := fallbackCauses[f.cause]; !helps {
		return res, err
	}
	o, spent := spendingOut(err)
	if !spent {
		o = e.markOut(ctx, bot.ID, bot.Brain, f)
	} else if !e.Spending.UsesFallback(ctx, bot.ID) {
		return res, err
	}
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
		f := e.classify(ctx, err, fb)
		if _, helps := fallbackCauses[f.cause]; helps && f.cause != domain.CauseSpending {
			e.markOut(ctx, bot.ID, fb, f)
		}
		t.fallbackNote = e.bothFailed(ctx, primary, o.Cause)
	}
	return res, err
}

func (a *actor) seqBefore(ctx context.Context, bot domain.Bot, in *input) int64 {
	if in.seq > 0 && in.again == nil {
		return in.seq - 1
	}
	n, _ := a.e.Store.LastSeq(ctx, bot.ThreadID)
	return n
}

func (a *actor) switchFromStandIn(ctx context.Context, bot domain.Bot, sw *switchReq) bool {
	s := a.loadStandIn(ctx)
	if s == nil {
		return false
	}
	if s.Brain.SameHarness(s.Primary) {
		a.saveStandIn(ctx, nil)
		return false
	}
	switch {
	case sw.to.SameHarness(s.Brain):
		_ = a.e.Store.DeleteRuntimeSessions(ctx, bot.ID, domain.HarnessKey(s.Primary))
		if rs, err := a.e.Store.RuntimeSession(ctx, bot.ID, domain.HarnessKey(sw.to)); err == nil {
			rs.Brain = sw.to
			_ = a.e.Store.PutRuntimeSession(ctx, rs)
		}
		a.saveStandIn(ctx, nil)
	case sw.to.SameHarness(s.Primary):
	default:
		a.saveStandIn(ctx, nil)
		return false
	}
	a.writeHandoff(ctx, bot, sw, domain.HandoffNative, "Switched to "+BrainLabel(sw.to))
	return true
}

func (a *actor) stopped(t *turnState) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return t.cancelled
}

func (h *turnHost) handOver(record func(runtime.Usage), to domain.Brain) {
	h.finish(false)
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.rusage != nil {
		record(*h.rusage)
		h.rusage = nil
	}
	tools := make(map[string]*toolCall, len(h.tools))
	for i, id := range h.toolOrder {
		tools["earlier:"+id] = h.tools[id]
		h.toolOrder[i] = "earlier:" + id
	}
	h.tools, h.plan = tools, nil
	h.bot.Brain = to
}

func (e *Engine) gapText(ctx context.Context, bot domain.Bot, after, before int64) string {
	lines, cut := e.recentTalk(ctx, bot, before, recentMessages, func(it domain.Item) bool { return it.Seq > after })
	if len(lines) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("[While your brain was not available, another brain answered as you in this chat. You do not remember it, so here is what was said:\n")
	if cut {
		b.WriteString("(The start is left out; search_history has it.)\n")
	}
	b.WriteString(strings.Join(lines, ""))
	b.WriteString("End of what you missed.]\n\n")
	return b.String()
}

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
