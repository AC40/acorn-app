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

// Routine runs beside the chat. Such a run has an actor of its own (key
// botID@routine:<id>, the pattern of group sessions) with a session that starts fresh for each run and closes
// after it, so the chat stays free. It writes into the bot's thread and
// shares the bot's home folder, memory, connections and approvals. The
// chat's own session learns of the results with the user's next message.

const (
	// maxBeside is how many runs work beside chats at the same time on this
	// server; each one is an agent process. More of them wait their turn.
	maxBeside = 4
	// besideNewsPrefix + bot id holds what the chat's session has not been
	// told yet.
	besideNewsPrefix = "beside_news:"
	maxBesideNews    = 8
	besideNewsRunes  = 1500
	// reportsInPrompt is how many earlier reports a run is given.
	reportsInPrompt   = 10
	reportPromptRunes = 600
	routineIDEnv      = "ACORN_ROUTINE_ID"
)

func besideKey(botID, routineID string) string { return tools.SessionOf(botID, routineID) }

// splitKeys takes an actor key apart: bot, bot@group or bot@routine:<id>.
func splitKeys(key string) (botID, groupID, routineID string) {
	botID, groupID = splitKey(key)
	if id, ok := strings.CutPrefix(groupID, tools.RoutineSession); ok {
		return botID, "", id
	}
	if strings.HasPrefix(groupID, tools.SideSession) {
		return botID, "", "" // see actor.side
	}
	return botID, groupID, ""
}

// CallerKey is CallKey for a call whose ctx also knows the session that made
// it (tools.WithCall): a run beside the chat, a side chat, a group, a task.
func CallerKey(ctx context.Context, botID, groupID, taskID string) string {
	if c, ok := tools.CallOf(ctx); ok && c.BotID == botID && groupID == "" && taskID == "" {
		groupID, taskID = c.GroupID, c.TaskID
	}
	if taskID != "" {
		return taskKey(botID, taskID)
	}
	if id := tools.RoutineOf(ctx); id != "" {
		return besideKey(botID, id)
	}
	if id := tools.SideOf(ctx); id != "" {
		return sideKey(botID, id)
	}
	return CallKey(botID, groupID, taskID)
}

// runsBeside says whether a routine runs in a session of its own: the user
// chose it, or its model belongs to another agent than the chat's.
func runsBeside(r domain.Routine, bot domain.Bot) bool {
	return r.Beside || (r.Brain != nil && !r.Brain.SameHarness(bot.Brain))
}

// brainFor is the brain of a turn: the routine's own model, else the bot's.
func (a *actor) brainFor(bot domain.Bot, in *input) domain.Brain {
	if in.runID == "" || in.routine == nil || in.routine.Brain == nil {
		return bot.Brain
	}
	b := *in.routine.Brain
	if a.beside == "" && !b.SameHarness(bot.Brain) {
		return bot.Brain // the bot moved to another agent while the run waited
	}
	return b
}

// keepsSettings says whether SetModel is enough to go from one brain to
// another. It cannot take back an option or a model the new brain leaves
// to the agent's default; then the session is opened again.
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

// besideConfig makes a session config that of a run beside the chat.
func (e *Engine) besideConfig(cfg *runtime.SessionConfig, routineID string) {
	if routineID == "" {
		return
	}
	cfg.Env[routineIDEnv] = routineID
	for i := range cfg.MCPServers {
		h := map[string]string{tools.RoutineHeader: routineID}
		for k, v := range cfg.MCPServers[i].Headers {
			h[k] = v
		}
		cfg.MCPServers[i].Headers = h
	}
	cfg.SystemPrompt += `
## This session

This session runs one of your routines beside your chat with the user. You do not see the chat here; if the task needs it, read it with thread_history. Your home folder and your memory are the same as in the chat, and the chat may work with them at the same time. Only your final message goes to the user.
`
}

// --- slots ---

// takeSlot lets a run beside the chat start when fewer than maxBeside work.
// Other sessions always start.
func (a *actor) takeSlot() bool {
	if a.beside == "" {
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

// afterBeside closes the session of a finished run and lets the next one start.
func (a *actor) afterBeside() {
	if a.beside == "" {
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

// --- lookup ---

// besideActors lists the sessions beside the chat of a bot ("" = all bots).
func (e *Engine) besideActors(botID string) []*actor {
	e.mu.Lock()
	defer e.mu.Unlock()
	var out []*actor
	for _, a := range e.actors {
		if a.beside != "" && (botID == "" || a.botID == botID) {
			out = append(out, a)
		}
	}
	return out
}

// besideRuns lists the runs that work beside a bot's chat now.
func (e *Engine) besideRuns(botID string) []domain.BesideRun {
	var out []domain.BesideRun
	for _, a := range e.besideActors(botID) {
		a.mu.Lock()
		if t := a.turn; t != nil && t.in.routine != nil {
			out = append(out, domain.BesideRun{RoutineID: a.beside, RoutineName: t.in.routine.Name, RunID: t.in.runID,
				TurnID: t.id, Waiting: len(a.approvals) > 0})
		}
		a.mu.Unlock()
	}
	slices.SortFunc(out, func(x, y domain.BesideRun) int { return strings.Compare(x.TurnID, y.TurnID) })
	return out
}

// besideOfTurn finds the session beside the chat that runs a turn.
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

// actorOfRun finds the session that runs a routine run or has it queued.
func (e *Engine) actorOfRun(botID, runID string) *actor {
	if runID == "" {
		return nil
	}
	list := e.besideActors(botID)
	if a := e.existingActor(botID); a != nil {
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

// publishBeside sends the bot's status after a change beside its chat.
func (a *actor) publishBeside() {
	if m := a.e.existingActor(a.botID); m != nil {
		m.publishStatus()
		return
	}
	if bot, err := a.e.Store.Bot(context.WithoutCancel(a.ctx), a.botID); err == nil {
		a.e.Bus.Publish(events.TypeBotStatus, map[string]any{"botId": a.botID, "status": a.e.StatusOf(bot)})
	}
}

// --- what the chat learns ---

type besideNote struct {
	At   time.Time `json:"at"`
	Text string    `json:"text"`
}

func (e *Engine) besideNotes(ctx context.Context, botID string) []besideNote {
	var ns []besideNote
	if v, err := e.Store.Setting(ctx, besideNewsPrefix+botID); err == nil && v != "" {
		_ = json.Unmarshal([]byte(v), &ns)
	}
	return ns
}

// TellLater keeps a line for the bot's chat session; it comes with the
// user's next message.
func (e *Engine) TellLater(ctx context.Context, botID, text string) {
	e.newsMu.Lock()
	defer e.newsMu.Unlock()
	ns := append(e.besideNotes(ctx, botID), besideNote{At: e.cfg.Now(), Text: domain.Truncate(strings.TrimSpace(text), besideNewsRunes)})
	if len(ns) > maxBesideNews {
		ns = ns[len(ns)-maxBesideNews:]
	}
	_ = e.Store.SetSetting(ctx, besideNewsPrefix+botID, string(domain.MustJSON(ns)))
}

func (e *Engine) takeBesideNotes(ctx context.Context, botID string) []besideNote {
	e.newsMu.Lock()
	defer e.newsMu.Unlock()
	ns := e.besideNotes(ctx, botID)
	if len(ns) > 0 {
		_ = e.Store.DeleteSetting(ctx, besideNewsPrefix+botID)
	}
	return ns
}

// noteBeside keeps the answer of a run beside the chat for the chat's session.
// It returns the answer as the user gets it.
func (e *Engine) noteBeside(ctx context.Context, bot domain.Bot, in *input, host *turnHost, final string) string {
	if in.routine == nil || e.isKept(in.routine) && in.routine.Notify == domain.NotifyNever || final == "" || strings.Contains(final, routines.NothingToReport) {
		return final
	}
	if e.Approvals != nil {
		e.Approvals.PassMarks(ctx, besideKey(bot.ID, in.routine.ID), bot.ID, bot.ID)
	}
	if e.isKept(in.routine) {
		// Only the last message: that is the one it can still change.
		final = cmp.Or(strings.TrimSpace(host.lastAssistantText()), final)
		if text := e.cfg.Kept.Reported(ctx, bot.ID, *in.routine, final); text != final {
			host.rewriteLast(ctx, text)
			final = text
		}
	}
	e.TellLater(ctx, bot.ID, fmt.Sprintf("Your routine %q ran beside this chat and told the user: %s", in.routine.Name, final))
	return final
}

// addBesideNews puts what happened beside the chat in front of a message
// of the user or of another bot.
func (a *actor) addBesideNews(ctx context.Context, bot domain.Bot, in *input, blocks []runtime.ContentBlock) []runtime.ContentBlock {
	if a.beside != "" || a.groupID != "" || a.side != "" || (in.kind != triggerUser && in.kind != triggerBot) || isSlashCommand(bot, in) || len(blocks) == 0 {
		return blocks
	}
	notes := a.e.takeBesideNotes(ctx, bot.ID)
	if len(notes) > 0 && a.e.Approvals != nil {
		a.e.Approvals.MarkKept(ctx, a.key, outside.Source{Kind: "history", Label: "What its routines reported", BotID: bot.ID, TurnID: in.runTurn})
	}
	if len(notes) == 0 || !a.rtHolds {
		return blocks // a new session gets the thread itself, with these answers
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

// --- what a run remembers ---

// routineMemory tells a run what earlier runs reported and which runs were
// missed before it.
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

// besideTask is what the results of background tasks need in front of them
// in a run beside the chat: its session is new and knows nothing of the
// turn that started the tasks.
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

// saidIn is the last message a bot wrote in a turn.
func (e *Engine) saidIn(ctx context.Context, threadID, turnID string) string {
	items, err := e.Store.ItemsByKind(ctx, threadID, []string{domain.KindAssistantMessage}, 0, 200)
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

// --- turn host ---

// answerData is the data of an answer item: quiet for a routine run that
// may have nothing to tell, and the routine's name for a run beside the
// chat, so that its answer is not taken for one of the chat.
func (h *turnHost) answerData(quiet bool) json.RawMessage {
	var d struct {
		Quiet   bool                  `json:"quiet,omitempty"`
		Routine *domain.AnswerRoutine `json:"routine,omitempty"`
	}
	d.Quiet = quiet
	d.Routine = h.routine
	return domain.MustJSON(d)
}

// toldUser is what the bot told the user with notify_user in this turn.
func (h *turnHost) toldUser() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []string
	for _, id := range h.toolOrder {
		var d domain.ToolCallData
		if json.Unmarshal(h.tools[id].Data, &d) != nil || d.Status != "completed" ||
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

// --- cards ---

// PostRoutineNotice implements routines.Enqueuer.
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

// suggestionTurn is a suggested routine in the transcript for a new session.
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
