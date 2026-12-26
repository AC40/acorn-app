package engine

import (
	"context"
	"errors"
	"strings"
	"time"

	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/runtime"
	"acorn/internal/threads"
)

// doSwitch moves the bot from one brain to another between turns.
//
//   - Same harness with a live session: SetModel inside the session.
//   - Same harness, no live session: the stored session is resumed later
//     with the new model.
//   - Other harness: the outgoing session writes a summary (fallback: one
//     built from the transcript), the engine stores compaction + handoff
//     items, and closes the old runtime. The next turn opens the new brain
//     with a handoff.
func (a *actor) doSwitch(sw *switchReq) {
	e := a.e
	ctx := a.ctx
	if brainEqual(sw.from, sw.to) {
		return
	}
	bot, err := e.Store.Bot(ctx, a.BotID)
	if err != nil {
		return
	}
	a.setState(domain.StateWorking, domain.Ptr("Switching brain"))
	defer a.setState(domain.StateIdle, nil)
	if a.switchFromStandIn(ctx, bot, sw) {
		return
	}

	if sw.from.SameHarness(sw.to) {
		native := false
		if a.rt != nil && a.rtBrain.SameHarness(sw.to) {
			if err := a.rt.SetModel(ctx, sw.to.Model, sw.to.Options); err == nil {
				a.rtBrain = sw.to
				native = true
				if sw.from.Model != sw.to.Model {
					e.windowUnknown(ctx, bot.ID)
				}
			}
		} else if a.rt == nil {
			native = true // resume the stored session with the new model
		}
		if native {
			harness := domain.HarnessKey(sw.to)
			if rs, err := e.Store.RuntimeSession(ctx, bot.ID, harness); err == nil {
				rs.Brain = sw.to
				_ = e.Store.PutRuntimeSession(ctx, rs)
			}
			a.writeHandoff(ctx, bot, sw, domain.HandoffNative, "Switched to "+BrainLabel(sw.to))
			return
		}
	}

	summary, mode := "", domain.HandoffSummary
	if a.rt != nil {
		sctx, cancel := context.WithTimeout(ctx, summarizeTimeout)
		s, err := a.rt.Summarize(sctx, SummaryInstructions)
		cancel()
		if err != nil && !errors.Is(err, runtime.ErrUnsupported) {
			e.Log.Warn("engine: summarize for handoff", "bot", bot.ID, "err", err)
		}
		summary = strings.TrimSpace(s)
	}
	if summary == "" {
		summary, mode = e.TranscriptSummary(ctx, bot), domain.HandoffTranscript
	}
	comp := domain.Item{ThreadID: bot.ThreadID, Kind: domain.KindCompaction, Author: threads.SystemAuthor(),
		Status: domain.ItemDone, Text: &summary, Data: domain.MustJSON(domain.CompactionData{Reason: "switch"})}
	if err := e.Writer.Create(ctx, &comp); err != nil {
		// The next brain reads the summary from this item, and no other place
		// has it. So the session that still knows the chat stays.
		e.Log.Error("engine: summary for a switch", "bot", bot.ID, "err", err)
		a.takeSwitchBack(ctx, sw)
		return
	}
	a.writeHandoff(ctx, bot, sw, mode, "Switched from "+BrainLabel(sw.from)+" to "+BrainLabel(sw.to))

	if a.rt != nil {
		_ = e.Store.DeleteRuntimeSessions(ctx, bot.ID, domain.HarnessKey(a.rtBrain)) // a fallback, else sw.from
	}
	a.closeRuntime()
	_ = e.Store.DeleteRuntimeSessions(ctx, bot.ID, domain.HarnessKey(sw.from))
	e.setContext(ctx, bot.ID, nil)
}

var errOtherBrain = errors.New("the bot has another brain by now")

// takeSwitchBack gives the bot the brain it had before, unless the user has
// chosen a third one meanwhile.
func (a *actor) takeSwitchBack(ctx context.Context, sw *switchReq) {
	var bot domain.Bot
	err := a.e.Store.UpdateBot(ctx, a.BotID, func(b *domain.Bot) error {
		if !brainEqual(b.Brain, sw.to) {
			return errOtherBrain
		}
		b.Brain, b.UpdatedAt = sw.from, a.e.cfg.Now()
		bot = *b
		return nil
	})
	if errors.Is(err, errOtherBrain) {
		return
	}
	if err != nil {
		a.e.Log.Error("engine: take a switch back", "bot", a.BotID, "err", err)
		return
	}
	a.writeSystem(ctx, bot, "", "warning", "", "The switch to "+BrainLabel(sw.to)+" did not work, because the chat so far could not be summed up and saved. "+
		bot.Name+" stays on "+BrainLabel(sw.from)+".")
	a.e.Decorate(&bot)
	a.e.Bus.Publish(events.TypeBotUpdated, bot)
}

// summarizeTimeout bounds the summary the old brain writes on a switch.
const summarizeTimeout = 45 * time.Second

func (a *actor) writeHandoff(ctx context.Context, bot domain.Bot, sw *switchReq, mode, label string) {
	it := domain.Item{ThreadID: bot.ThreadID, Kind: domain.KindHandoff, Author: threads.SystemAuthor(),
		Status: domain.ItemDone, Text: &label,
		Data: domain.MustJSON(domain.HandoffData{FromBrain: sw.from, ToBrain: sw.to, Mode: mode})}
	_ = a.e.Writer.Create(ctx, &it)
}
