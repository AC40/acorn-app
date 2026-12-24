package engine

import (
	"context"
	"errors"
	"strings"

	"acorn/internal/domain"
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
	bot, err := e.Store.Bot(ctx, a.botID)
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
		sctx, cancel := context.WithTimeout(ctx, e.cfg.SummarizeTimeout)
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
	_ = e.Writer.Create(ctx, &comp)
	a.writeHandoff(ctx, bot, sw, mode, "Switched from "+BrainLabel(sw.from)+" to "+BrainLabel(sw.to))

	if a.rt != nil {
		_ = e.Store.DeleteRuntimeSessions(ctx, bot.ID, domain.HarnessKey(a.rtBrain)) // a fallback, else sw.from
	}
	a.closeRuntime()
	_ = e.Store.DeleteRuntimeSessions(ctx, bot.ID, domain.HarnessKey(sw.from))
	e.setContext(ctx, bot.ID, nil)
}

func (a *actor) writeHandoff(ctx context.Context, bot domain.Bot, sw *switchReq, mode, label string) {
	it := domain.Item{ThreadID: bot.ThreadID, Kind: domain.KindHandoff, Author: threads.SystemAuthor(),
		Status: domain.ItemDone, Text: &label,
		Data: domain.MustJSON(domain.HandoffData{FromBrain: sw.from, ToBrain: sw.to, Mode: mode})}
	_ = a.e.Writer.Create(ctx, &it)
}
