package engine

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"acorn/internal/domain"
	"acorn/internal/threads"
)

// maxRestartAge is how old the last sign of life of a turn may be for it to
// go on by itself after a restart. After a longer stop the user may have
// done the work another way, so the bot asks first.
const maxRestartAge = 30 * time.Minute

// cutTurn is a turn that the stop of the server cut off.
type cutTurn struct {
	turn  domain.Turn
	bot   domain.Bot
	group string
	side  string
	front bool         // a front session did it (front.go)
	item  *domain.Item // its input
	again continuation // the work it took up itself
	work  workDone
	last  time.Time // its last sign of life
}

// cutTurns reads the turns a stop of the server cut off, before anything
// marks them as ended.
func (e *Engine) cutTurns(ctx context.Context) []cutTurn {
	again, _ := e.Store.SettingsWithPrefix(ctx, againPrefix)
	for k := range again {
		_ = e.Store.DeleteSetting(ctx, k)
	}
	turns, err := e.Store.RunningTurns(ctx)
	if err != nil {
		e.Log.Warn("engine: turns cut off by the restart", "err", err)
		return nil
	}
	var out []cutTurn
	for _, t := range turns {
		c := cutTurn{turn: t, last: t.StartedAt}
		if c.bot, err = e.Store.Bot(ctx, t.BotID); err != nil {
			continue // deleted
		}
		if t.ThreadID != c.bot.ThreadID {
			if g, err := e.Store.GroupByThread(ctx, t.ThreadID); err == nil && isMember(g, t.BotID) {
				c.group = g.ID
			} else if s, err := e.Store.SideByThread(ctx, t.ThreadID); err == nil {
				c.side = s.ID
			} else {
				continue // background tasks go on in their own way (restoreTasks)
			}
			c.bot.ThreadID = t.ThreadID
		}
		c.front = c.group == "" && c.side == "" && slices.Contains(e.frontTold(ctx, c.bot.ID), t.ID)
		if v := again[againPrefix+t.ID]; v != "" {
			_ = json.Unmarshal([]byte(v), &c.again)
		}
		if t.InputItemID != "" {
			if it, err := e.Store.Item(ctx, t.InputItemID); err == nil {
				c.item = &it
			}
		}
		c.again.Turns = append(c.again.Turns, t.ID)
		c.work = e.workOf(ctx, t.ThreadID, c.again.Turns)
		if items, err := e.Store.TurnItems(ctx, t.ThreadID, t.ID); err == nil {
			for _, it := range items {
				if it.UpdatedAt.After(c.last) {
					c.last = it.UpdatedAt
				}
			}
		}
		out = append(out, c)
	}
	return out
}

// goOnAfterRestart lets the turns go on that a restart cut off. It does so
// by itself when that is safe, and else leaves a card with "Continue":
//
//   - an action with an effect was running (did the mail go out?),
//   - the same work was cut off by a restart before,
//   - the server was off for long,
//   - it was a run of a routine, which nobody may want late.
func (e *Engine) goOnAfterRestart(ctx context.Context, cut []cutTurn) {
	// Work that waited to go on when the server stopped a second time.
	lost, _ := e.Store.SettingsWithPrefix(ctx, restartPrefix)
	for k, v := range lost {
		_ = e.Store.DeleteSetting(ctx, k)
		var con continuation
		if json.Unmarshal([]byte(v), &con) != nil || len(con.Turns) == 0 {
			continue
		}
		if c, ok := e.cutAgain(ctx, con); ok {
			e.offerContinue(ctx, c)
		}
	}
	fronts := map[string]int{}
	for _, c := range cut {
		in, start := e.cutInput(ctx, c)
		if in != nil {
			in.apart = e.apartOf(ctx, c, cut)
		}
		if c.turn.Trigger == triggerTaskResults && in != nil {
			// restoreTasks wakes the bot with these results again.
			con := e.restartOf(ctx, c)
			e.wakesAgain.Store(in.batchID, con)
			continue
		}
		if in == nil || !e.safeToGoOn(c, in) {
			e.offerContinue(ctx, c)
			continue
		}
		in.again = e.restartOf(ctx, c)
		if n := fronts[c.bot.ID] + 1; c.front && n <= maxFronts {
			// The chat's own session goes on with its work at the same time.
			fronts[c.bot.ID] = n
			e.actorFor(frontKey(c.bot.ID, n)).enqueue(in)
			continue
		}
		start(in)
	}
}

// apartOf lists what the other sessions of the same chat were asked when the
// server stopped. Each goes on, or waits for "Continue", by itself.
func (e *Engine) apartOf(ctx context.Context, c cutTurn, cut []cutTurn) []string {
	var out []string
	for _, o := range cut {
		if o.turn.ID != c.turn.ID && o.bot.ID == c.bot.ID && o.turn.ThreadID == c.turn.ThreadID && o.item != nil {
			if text := e.askedIn(ctx, c.bot.ID, *o.item); text != "" {
				out = append(out, text)
			}
		}
	}
	return out
}

func (e *Engine) restartOf(ctx context.Context, c cutTurn) *continuation {
	con := c.again
	con.Why, con.By, con.Item = whyText("", byRestart), byRestart, ""
	con.claim = restartPrefix + c.turn.ID
	_ = e.Store.SetSetting(ctx, con.claim, string(domain.MustJSON(con)))
	return &con
}

func (e *Engine) cutAgain(ctx context.Context, con continuation) (cutTurn, bool) {
	t, err := e.Store.Turn(ctx, con.Turns[len(con.Turns)-1])
	if err != nil {
		return cutTurn{}, false
	}
	c := cutTurn{turn: t, again: con}
	if c.bot, err = e.Store.Bot(ctx, t.BotID); err != nil {
		return c, false
	}
	c.bot.ThreadID = t.ThreadID
	if it, err := e.Store.Item(ctx, t.InputItemID); err == nil {
		c.item = &it
	}
	c.work = e.workOf(ctx, t.ThreadID, con.Turns)
	return c, true
}

func (e *Engine) safeToGoOn(c cutTurn, in *input) bool {
	bot := c.bot
	bot.Brain = c.turn.Brain
	return len(c.work.unclear) == 0 && c.again.By != byRestart && e.cfg.Now().Sub(c.last) <= maxRestartAge &&
		c.turn.Trigger != triggerRoutine && !isSlashCommand(bot, in)
}

// cutInput rebuilds the input of a cut turn (nil when it cannot).
func (e *Engine) cutInput(ctx context.Context, c cutTurn) (*input, func(*input)) {
	if c.item == nil || c.turn.Trigger == triggerRoutine {
		return nil, nil
	}
	if c.item.Kind == domain.KindUserMessage && userData(*c.item).Call != "" {
		return nil, nil // the call is over
	}
	in, start, err := e.inputAgain(ctx, domain.Item{}, domain.Recovery{Turns: c.again.Turns})
	if err != nil {
		return nil, nil
	}
	return in, func(in *input) { _ = start(in) }
}

// offerContinue leaves an error item with "Continue" for a cut turn.
func (e *Engine) offerContinue(ctx context.Context, c cutTurn) {
	rec := domain.Recovery{Cause: domain.CauseInterrupted, State: domain.RecoveryOpen, BotID: c.bot.ID, Brain: c.turn.Brain,
		Source: e.sourceOf(ctx, c.turn.Brain), Turns: c.again.Turns, Ran: len(c.work.ran), Actions: titles(c.work.ran), Unclear: titles(c.work.unclear)}
	in := &input{kind: c.turn.Trigger}
	if c.item != nil {
		in.itemID = c.item.ID
		switch c.item.Kind {
		case domain.KindUserMessage:
			in.callTask = userData(*c.item).Call != ""
		case domain.KindRoutineRun:
			var d domain.RoutineRunData
			_ = json.Unmarshal(c.item.Data, &d)
			in.runID = d.RunID
			rec.Routine = &domain.AnswerRoutine{ID: d.RoutineID, Name: d.RoutineName}
			e.lostRuns.Store(c.bot.ID+"\n"+d.RoutineName, true)
		}
	}
	rec.CanRetry = e.canRetry("", in)
	text := "The server restarted while " + c.bot.Name + " was working."
	hint := "Continue, or write what to do instead."
	if len(c.work.unclear) > 0 {
		hint = "This action was running and may have taken effect: " + strings.Join(rec.Unclear, ", ") + ". " + hint
	}
	turnID := c.turn.ID
	it := domain.Item{ThreadID: c.turn.ThreadID, TurnID: &turnID, Kind: domain.KindError, Author: threads.SystemAuthor(), Status: domain.ItemDone,
		Text: &text, Data: domain.MustJSON(domain.ErrorData{Code: "interrupted", Hint: hint, Recovery: &rec})}
	if err := e.Writer.Create(ctx, &it); err != nil {
		e.Log.Warn("engine: note about a cut turn", "err", err)
	}
}

// lostRunHasCard says whether a run that the restart cut off has its card
// with "Continue" already, so that no second line says the same.
func (e *Engine) lostRunHasCard(ctx context.Context, bot domain.Bot, text string) bool {
	found := false
	e.lostRuns.Range(func(k, _ any) bool {
		id, name, _ := strings.Cut(k.(string), "\n")
		if id == bot.ID && strings.HasPrefix(text, name+" did not finish") {
			found = true
			e.lostRuns.Delete(k)
			return false
		}
		return true
	})
	return found
}
