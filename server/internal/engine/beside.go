package engine

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"acorn/internal/domain"
	"acorn/internal/events"
	"acorn/internal/outside"
	"acorn/internal/routines"
	"acorn/internal/runtime"
	"acorn/internal/threads"
	"acorn/internal/tools"
	"acorn/internal/usertz"
)

const (
	maxBeside         = 4
	besideNewsPrefix  = "beside_news:"
	maxBesideNews     = 8
	besideNewsRunes   = 1500
	reportsInPrompt   = 10
	reportPromptRunes = 600
)

func callerSession(ctx context.Context, botID, groupID string) domain.Session {
	if c := tools.CallOf(ctx); c.BotID == botID && groupID == "" {
		return c.Session
	}
	return domain.GroupSession(botID, groupID)
}

func runsBeside(r domain.Routine, bot domain.Bot) bool {
	return r.Beside || (r.Brain != nil && !r.Brain.SameHarness(bot.Brain))
}

func (a *actor) brainFor(bot domain.Bot, in *input) domain.Brain {
	if in.runID == "" || in.routine == nil || in.routine.Brain == nil {
		return bot.Brain
	}
	b := *in.routine.Brain
	if a.RoutineID() == "" && !b.SameHarness(bot.Brain) {
		return bot.Brain
	}
	return b
}

func keepsSettings(from, to runtime.Brain) bool {
	if to.Model == "" && from.Model != "" {
		return false
	}
	for k := range from.Options {
		if _, ok := to.Options[k]; !ok {
			return false
		}
	}
	return true
}

const besidePrompt = `
## This session

This session runs one of your routines beside your chat with the user. You do not see the chat here; if the task needs it, read it with thread_history. Your home folder and your memory are the same as in the chat, and the chat may work with them at the same time. Only your final message goes to the user.
`

func (a *actor) takeSlot() bool {
	if a.RoutineID() == "" {
		return true
	}
	a.e.besideMu.Lock()
	defer a.e.besideMu.Unlock()
	if a.e.besideN >= maxBeside {
		return false
	}
	a.e.besideN++
	return true
}

func (a *actor) afterBeside() {
	if a.RoutineID() == "" {
		return
	}
	a.closeRuntime()
	e := a.e
	e.besideMu.Lock()
	e.besideN--
	e.besideMu.Unlock()
	for _, b := range e.besideActors("") {
		b.poke()
	}
}

func (e *Engine) besideActors(botID string) []*actor {
	e.mu.Lock()
	defer e.mu.Unlock()
	var out []*actor
	for _, a := range e.actors {
		if a.RoutineID() != "" && (botID == "" || a.BotID == botID) {
			out = append(out, a)
		}
	}
	return out
}

func (e *Engine) besideRuns(botID string) []domain.BesideRun {
	var out []domain.BesideRun
	for _, a := range e.besideActors(botID) {
		a.mu.Lock()
		if t := a.turn; t != nil && t.in.routine != nil {
			out = append(out, domain.BesideRun{RoutineID: a.RoutineID(), RoutineName: t.in.routine.Name, RunID: t.in.runID,
				TurnID: t.id, Waiting: len(a.approvals) > 0})
		}
		a.mu.Unlock()
	}
	slices.SortFunc(out, func(x, y domain.BesideRun) int { return strings.Compare(x.TurnID, y.TurnID) })
	return out
}

func (e *Engine) besideOfTurn(botID, turnID string) *actor {
	if turnID == "" {
		return nil
	}
	for _, a := range e.besideActors(botID) {
		if a.currentTurnID() == turnID {
			return a
		}
	}
	return nil
}

func (e *Engine) actorOfRun(botID, runID string) *actor {
	if runID == "" {
		return nil
	}
	list := e.besideActors(botID)
	if a := e.existingActor(domain.ChatSession(botID)); a != nil {
		list = append(list, a)
	}
	for _, a := range list {
		if a.hasRun(runID) {
			return a
		}
	}
	return nil
}

func (a *actor) hasRun(runID string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.turn != nil && a.turn.in.runID == runID {
		return true
	}
	return slices.ContainsFunc(a.queue, func(in *input) bool { return in.runID == runID })
}

func (a *actor) publishBeside() {
	if m := a.e.existingActor(domain.ChatSession(a.BotID)); m != nil {
		m.publishStatus()
		return
	}
	if bot, err := a.e.Store.Bot(context.WithoutCancel(a.ctx), a.BotID); err == nil {
		a.e.Bus.Publish(events.TypeBotStatus, map[string]any{"botId": a.BotID, "status": a.e.StatusOf(bot)})
	}
}

type besideNote struct {
	At   time.Time `json:"at"`
	Text string    `json:"text"`
}

func (e *Engine) TellLater(ctx context.Context, botID, text string) {
	e.newsMu.Lock()
	defer e.newsMu.Unlock()
	ns, _ := loadState[[]besideNote](ctx, e, besideNewsPrefix+botID)
	ns = append(ns, besideNote{At: e.cfg.Now(), Text: domain.Truncate(strings.TrimSpace(text), besideNewsRunes)})
	if len(ns) > maxBesideNews {
		ns = ns[len(ns)-maxBesideNews:]
	}
	e.saveState(ctx, besideNewsPrefix+botID, ns)
}

func (e *Engine) takeBesideNotes(ctx context.Context, botID string) []besideNote {
	e.newsMu.Lock()
	defer e.newsMu.Unlock()
	ns, _ := loadState[[]besideNote](ctx, e, besideNewsPrefix+botID)
	if len(ns) > 0 {
		e.dropState(ctx, besideNewsPrefix+botID)
	}
	return ns
}

func (e *Engine) noteBeside(ctx context.Context, bot domain.Bot, in *input, host *turnHost, final string) string {
	if in.routine == nil || e.isKept(in.routine) && in.routine.Notify == domain.NotifyNever || final == "" || strings.Contains(final, routines.NothingToReport) {
		return final
	}
	e.Approvals.PassMarks(ctx, domain.RoutineSession(bot.ID, in.routine.ID), domain.ChatSession(bot.ID), bot.ID)
	if e.isKept(in.routine) {
		final = cmp.Or(strings.TrimSpace(host.lastAssistantText()), final)
		if text := e.cfg.Kept.Reported(ctx, bot.ID, *in.routine, final); text != final {
			host.rewriteLast(ctx, text)
			final = text
		}
	}
	e.TellLater(ctx, bot.ID, fmt.Sprintf("Your routine %q ran beside this chat and told the user: %s", in.routine.Name, final))
	return final
}

func (a *actor) addBesideNews(ctx context.Context, bot domain.Bot, in *input, blocks []runtime.ContentBlock) []runtime.ContentBlock {
	if !a.isChat() || (in.kind != domain.TurnByUser && in.kind != domain.TurnByBot) || isSlashCommand(bot, in) || len(blocks) == 0 {
		return blocks
	}
	notes := a.e.takeBesideNotes(ctx, bot.ID)
	if len(notes) > 0 {
		a.e.Approvals.MarkKept(ctx, a.Session, outside.Source{Kind: "history", Label: "What its routines reported", BotID: bot.ID, TurnID: in.runTurn})
	}
	if len(notes) == 0 || !a.rtHolds {
		return blocks
	}
	loc := usertz.Location(ctx, a.e.Store)
	var b strings.Builder
	b.WriteString("[Since your last turn in this chat:\n")
	for _, n := range notes {
		fmt.Fprintf(&b, "- %s: %s\n", n.At.In(loc).Format("Mon 2 Jan 15:04"), n.Text)
	}
	b.WriteString("The user can see this in the thread.]\n\n")
	out := slices.Clone(blocks)
	out[0].Text = b.String() + out[0].Text
	return out
}

func (e *Engine) routineMemory(ctx context.Context, in *input, loc *time.Location) string {
	r := in.routine
	if r == nil {
		return ""
	}
	var b strings.Builder
	if m := r.MissedRuns; m != nil {
		fmt.Fprintf(&b, "[This run is late: the server was off, and it also stands for %d earlier runs since %s. Cover that whole time.]\n\n",
			m.Count, m.First.In(loc).Format("Mon 2 Jan 15:04"))
	}
	if !r.Remembers() {
		return b.String()
	}
	reports, err := e.Store.RoutineReports(ctx, r.ID, reportsInPrompt)
	if err != nil || len(reports) == 0 {
		return b.String()
	}
	b.WriteString("[The user already got these reports from earlier runs of this routine, newest first:\n")
	for _, rep := range reports {
		fmt.Fprintf(&b, "- %s: %s\n", rep.CreatedAt.In(loc).Format("Mon 2 Jan 15:04"), domain.Truncate(oneLine(rep.Text), reportPromptRunes))
	}
	b.WriteString("Do not report the same things again. Report only what is new or has changed since then. ")
	if r.Notify == domain.NotifyOnFindings {
		b.WriteString("If all you found was reported before, there is nothing to tell.")
	} else {
		b.WriteString("If all you found was reported before, say in one short sentence that nothing is new.")
	}
	b.WriteString(" A task that is meant to say the same thing each time, such as a reminder, still does so.]\n\n")
	return b.String()
}

func (e *Engine) besideTask(ctx context.Context, in *input) string {
	if !in.origin.Beside || in.routine == nil {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "[You work on a run of your routine %q. Its task is:]\n%s\n", in.routine.Name, in.routine.Prompt)
	if it, err := e.Store.Item(ctx, in.origin.InputItemID); err == nil {
		var d domain.RoutineRunData
		_ = json.Unmarshal(it.Data, &d)
		if c := domain.Deref(d.Context); c != "" {
			b.WriteString("\n" + c + "\n")
		}
		if turn := domain.Deref(it.TurnID); turn != "" {
			if said := e.saidIn(ctx, it.ThreadID, turn); said != "" {
				b.WriteString("\n[Earlier in this run you started background tasks and wrote:]\n" + domain.Truncate(said, 4000) + "\n")
			}
		}
	}
	return b.String() + "\n"
}

func (e *Engine) saidIn(ctx context.Context, threadID, turnID string) string {
	items, err := e.Store.ItemsByKind(ctx, threadID, []domain.ItemKind{domain.KindAssistantMessage}, 0, 200)
	if err != nil {
		return ""
	}
	for i := len(items) - 1; i >= 0; i-- {
		if domain.Deref(items[i].TurnID) == turnID && domain.Deref(items[i].Text) != "" {
			return *items[i].Text
		}
	}
	return ""
}

func (h *turnHost) answerData(quiet bool) json.RawMessage {
	return domain.MustJSON(domain.AnswerData{Quiet: quiet, Routine: h.routine})
}

func (h *turnHost) toldUser() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []string
	for _, id := range h.toolOrder {
		d := h.tools[id].data
		if d.Status != "completed" ||
			domain.Deref(d.Server) != "acorn" || domain.Deref(d.Tool) != "notify_user" {
			continue
		}
		var in struct {
			Title string `json:"title"`
			Body  string `json:"body"`
		}
		if json.Unmarshal(d.Input, &in) == nil {
			out = append(out, strings.TrimSpace(in.Title+": "+in.Body))
		}
	}
	return strings.Join(out, "\n")
}

func (e *Engine) PostRoutineNotice(ctx context.Context, botID, text string, d domain.RoutineNoticeData) (string, error) {
	bot, err := e.Store.Bot(ctx, botID)
	if err != nil {
		return "", err
	}
	it := domain.Item{ThreadID: bot.ThreadID, Kind: domain.KindRoutineNotice, Author: threads.RoutineAuthor(d.RoutineID, d.RoutineName),
		Status: domain.ItemDone, Text: &text, Data: domain.MustJSON(d)}
	if err := e.Writer.Create(ctx, &it); err != nil {
		return "", err
	}
	return it.ID, nil
}

func suggestionTurn(bot domain.Bot, it domain.Item) runtime.HandoffTurn {
	var d domain.RoutineSuggestionData
	_ = json.Unmarshal(it.Data, &d)
	what := map[string]string{domain.SuggestionAdded: "the user added it", domain.SuggestionDismissed: "the user said no"}[d.State]
	if what == "" {
		what = "no answer yet"
	}
	return runtime.HandoffTurn{Role: "assistant", Author: bot.Name,
		Text: fmt.Sprintf("(suggested the routine %q, %s: %s)", d.Routine.Name, d.WhenText, what)}
}
