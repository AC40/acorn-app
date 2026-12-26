package engine

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"acorn/internal/approvals"
	"acorn/internal/approvals/evidence"
	"acorn/internal/domain"
	"acorn/internal/outside"
)

// The engine's half of the safety check (approvals/check.go): it knows what
// a turn works on and whose words that are, sees the bots' own web tools, and
// runs the reviewer.

// --- what a turn works on ---

// routineRunes is how much of the prompt of a routine the check gets.
const routineRunes = 3000

// TurnInfo describes a turn for the safety check. Without a turn it goes by
// the thread: a command that runs as a background task has no turn.
func (e *Engine) TurnInfo(ctx context.Context, botID, turnID, threadID string) approvals.TurnInfo {
	info := approvals.TurnInfo{Session: domain.ChatSession(botID)}
	bot, err := e.Store.Bot(ctx, botID)
	a := e.actorOfTurn(turnID)
	if a != nil && err != nil {
		bot, err = e.Store.Bot(ctx, a.BotID)
	}
	if err == nil {
		info.BotName, info.Instructions, info.Folder = bot.Name, bot.Instructions, e.Files.HomeDir(bot.Handle)
	}
	if a == nil {
		if threadID != "" {
			if t, err := e.Store.TaskByThread(ctx, threadID); err == nil {
				info.Session = domain.TaskSession(t.WorkerID, t.ID)
				e.describeTask(ctx, &info, t)
				return info
			}
		}
		if err == nil {
			info.UserSaid = e.evidence.UserSaid(ctx, bot.ThreadID)
			e.evidence.Thread(ctx, &info, bot.ThreadID)
		}
		return info
	}
	info.Session = a.Session
	thread := bot.ThreadID
	if a.GroupID() != "" {
		if g, err := e.Store.Group(ctx, a.GroupID()); err == nil {
			thread = g.ThreadID
		}
	}
	if a.TaskID() != "" {
		if t, err := e.Store.Task(ctx, a.TaskID()); err == nil {
			e.describeTask(ctx, &info, t)
			return info
		}
	}
	if in := a.currentInput(); in != nil {
		switch {
		case in.routine != nil:
			info.Job, info.JobFrom = fmt.Sprintf("Routine “%s”: %s", in.routine.Name, in.routine.Prompt), e.routineFrom(ctx, *in.routine)
		case in.kind == domain.TurnByBot:
			info.Job, info.JobFrom = in.text, approvals.JobOfBot
		case in.kind == domain.TurnByUser && in.source != nil && in.source.Kind == domain.SourceEmail:
			info.Job, info.JobFrom = "Answer an email that came in. Subject: "+in.source.Subject, "somebody who sent the bot an email"
		}
	}
	var before []string
	if a.Kind == domain.SessionSide {
		// It starts from the chat, and has a thread of its own.
		before = e.evidence.UserSaid(ctx, thread)
		if r, err := e.Store.Side(ctx, a.ID); err == nil {
			thread = r.ThreadID
		}
	}
	info.UserSaid = append(e.evidence.UserSaid(ctx, thread), before...)
	e.evidence.Thread(ctx, &info, thread)
	return info
}

// describeTask fills in the job of a background task and what the user wrote
// where it was started.
func (e *Engine) describeTask(ctx context.Context, info *approvals.TurnInfo, t domain.Task) {
	info.Job, info.JobFrom = t.Prompt, approvals.JobOfBot
	e.evidence.Thread(ctx, info, t.ThreadID)
	if t.Kind == domain.TaskCommand {
		info.Job = "Run this command in the background: " + t.Prompt
	}
	if t.StartedBy == "user" {
		info.JobFrom = approvals.JobOfUser
	}
	if t.Origin.RoutineID != "" {
		if r, err := e.Store.Routine(ctx, t.Origin.RoutineID); err == nil {
			if e.routineFrom(ctx, r) == approvals.JobOfUser {
				info.UserSaid = append(info.UserSaid, fmt.Sprintf("(Routine “%s”) %s", r.Name, domain.Truncate(r.Prompt, routineRunes)))
			}
		}
	}
	thread := ""
	if g := domain.Deref(t.GroupID); g != "" {
		if g, err := e.Store.Group(ctx, g); err == nil {
			thread = g.ThreadID
		}
	} else if owner, err := e.Store.Bot(ctx, t.OwnerID); err == nil {
		thread = owner.ThreadID
	}
	info.UserSaid = append(info.UserSaid, e.evidence.UserSaid(ctx, thread)...)
	info.UserSaid = append(info.UserSaid, e.evidence.UserSaid(ctx, t.ThreadID)...)
}

// routineFrom says whose words the prompt of a routine is. One that a bot
// made after it had read text of others is that bot's: the check or the user
// let it pass, but an address in it is none that the user wrote.
func (e *Engine) routineFrom(ctx context.Context, r domain.Routine) string {
	if r.CreatedBy == domain.CreatedByBot && e.Approvals.Marked(ctx, domain.PromptSession(r.ID)) {
		return approvals.JobOfBot
	}
	return approvals.JobOfUser
}

func (e *Engine) actorOfTurn(turnID string) *actor {
	if turnID == "" {
		return nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, a := range e.actors {
		if a.currentTurnID() == turnID {
			return a
		}
	}
	return nil
}

// --- what a session reads ---

// markInput marks a session whose turn starts with text of other people, or
// with the words of a session that has read some.
func (a *actor) markInput(ctx context.Context, bot domain.Bot, in *input, turnID string) {
	s := a.e.Approvals
	mark := func(kind, label string, senders ...string) {
		s.MarkSession(ctx, a.Session, outside.Source{Kind: kind, Label: label, Senders: senders, BotID: bot.ID, TurnID: turnID})
	}
	if a.RoutineID() != "" && a.rt == nil && in.kind == domain.TurnByRoutine && in.again == nil {
		s.ClearMarks(ctx, a.Session) // the run starts with an empty memory
	}
	// Each turn, because a mark ends and the prompt stays.
	by, err := a.e.Memory.Others(ctx, bot.ID)
	if err != nil {
		by = []string{"others"} // the safe side
	}
	for _, who := range by {
		mark("memory", "What it remembers from "+who)
	}
	if in.again != nil {
		a.markAgain(ctx, bot, in.again.Turns, mark)
	}
	if a.isFront() && a.rt == nil {
		s.ClearMarks(ctx, a.Session) // it starts anew; the chat has kept its marks
	}
	if a.Kind == domain.SessionSide || a.isFront() {
		a.markSideQuestion(ctx, bot)
	}
	if in.kind == domain.TurnByRoutine && in.routine != nil {
		s.PassMarks(ctx, domain.PromptSession(in.routine.ID), a.Session, bot.ID)
		if a.RoutineID() != "" && in.routine.Remembers() {
			if l, err := a.e.Store.RoutineReports(ctx, in.routine.ID, 1); err != nil || len(l) > 0 {
				s.MarkKept(ctx, a.Session, outside.Source{Kind: "history", Label: "Earlier reports of “" + in.routine.Name + "”", BotID: bot.ID, TurnID: turnID})
			}
		}
	}
	a.markRead(ctx, bot, in, turnID)
	if in.runID != "" && in.kind == domain.TurnByRoutine {
		name := ""
		if in.routine != nil {
			name = " of “" + in.routine.Name + "”"
		}
		switch in.runTrigger {
		case domain.TriggerWebhook:
			mark("webhook", "Webhook call"+name)
		case domain.TriggerWatch:
			mark("watch", "What the watch"+name+" found")
		case domain.TriggerEvent:
			mark("event", "App events"+name)
			if len(in.senders) > 0 {
				mark("mail", "", in.senders...)
			}
		}
	}
	if in.kind == domain.TurnByTaskResults {
		for _, t := range in.results {
			s.PassMarks(ctx, domain.TaskSession(t.WorkerID, t.ID), a.Session, bot.ID)
		}
	}
	if a.GroupID() != "" {
		// It reads what the other members wrote in the group.
		g, err := a.e.Store.Group(ctx, a.GroupID())
		if err != nil {
			mark("other", "What the group wrote") // the safe side
		}
		for _, m := range g.MemberIDs {
			s.PassMarks(ctx, domain.GroupSession(m, g.ID), a.Session, bot.ID)
		}
	}
}

// markRead marks a session for the message itself: a mail, a file, a text
// that the user only passed on with a button. It also covers a message that
// joins a running turn.
func (a *actor) markRead(ctx context.Context, bot domain.Bot, in *input, turnID string) {
	s := a.e.Approvals
	mark := func(kind, label string, senders ...string) {
		s.MarkSession(ctx, a.Session, outside.Source{Kind: kind, Label: label, Senders: senders, BotID: bot.ID, TurnID: turnID})
	}
	if in.source != nil && in.source.Kind == domain.SourceEmail {
		// Without an address it is still a sender: else the others that the
		// session has read would pass for the only ones.
		mark("mail", "", firstOf(in.source.FromAddress, "somebody unknown"))
	}
	if in.others != "" {
		mark("other", in.others)
	}
	for _, att := range in.attachments {
		if !strings.HasPrefix(att.MimeType, "image/") {
			mark("file", "File “"+att.Name+"”")
		}
	}
}

// markTranscript marks a session that starts with what stands in a thread:
// the marks of its own come with it, but a run beside the chat that still
// works, or one that broke off, has written there too.
func (a *actor) markTranscript(ctx context.Context, bot domain.Bot) {
	for _, b := range a.e.besideActors(bot.ID) {
		a.e.Approvals.PassMarks(ctx, b.Session, a.Session, bot.ID)
	}
	a.markFronts(ctx, bot)
}

// markTool notes what the brain's own tools read. Acorn cannot wrap their
// results (they never pass through it), but it sees the call. A mark is set
// when the call starts, so nothing the result says can come first.
//
// A call counts once it has ended, or when the turn ends while it runs (an
// output alone says nothing: some agents describe a call there that has not
// started): before that its own address would mark the session, and the check
// of a first push would speak of a page nobody has read.
func (h *turnHost) markTool(d domain.ToolCallData, turnOver bool) {
	if h.refused[d.ToolCallID] || !(turnOver || d.Ended()) {
		return
	}
	if h.marked == nil {
		h.marked = map[string]bool{}
	}
	h.a.markOutside(d, h.turnID, h.marked)
}

// markOutside marks the session with what a call read. seen (may be nil) are
// the sources that are noted already.
func (a *actor) markOutside(d domain.ToolCallData, turnID string, seen map[string]bool) {
	s := a.e.Approvals
	if domain.Deref(d.Server) != "" {
		return // Acorn's tools and the connections mark for themselves
	}
	sources := evidence.SourcesOf(d)
	if bot, err := a.e.Store.Bot(a.ctx, a.BotID); err != nil {
		sources = append(sources, outside.Source{Kind: "file", Label: "A file it read"}) // the safe side
	} else {
		sources = append(sources, a.e.evidence.FilesOf(a.ctx, bot, d).Sources()...)
	}
	for _, src := range sources {
		if seen[src.Label] {
			continue
		}
		if seen != nil {
			seen[src.Label] = true
		}
		src.BotID, src.TurnID = a.BotID, turnID
		s.MarkSession(context.WithoutCancel(a.ctx), a.Session, src)
	}
}

// ReviewAllowed notes at the step in the thread why the safety check let it pass.
func (e *Engine) ReviewAllowed(req approvals.Request, rev domain.ApprovalReview) {
	a := e.actorOfTurn(req.TurnID)
	if a == nil {
		return
	}
	a.mu.Lock()
	var h *turnHost
	if a.turn != nil {
		h = a.turn.host
	}
	a.mu.Unlock()
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, id := range slices.Backward(h.toolOrder) {
		c := h.tools[id]
		d := c.data
		if d.Checked != "" || d.Ended() {
			continue
		}
		same := req.Tool != "" && domain.Deref(d.Tool) == req.Tool || req.Tool == "" && (d.Subject() == req.Preview || d.Title == req.Title)
		if same {
			c.data.Checked = rev.Reason
			h.save(c)
			return
		}
	}
}

// --- what the user hears ---

// ReviewBlocked tells the user that the check stopped something, when nobody may
// be looking: in the chat they see the card.
func (e *Engine) ReviewBlocked(r domain.ApprovalRequest) {
	bot, err := e.Store.Bot(context.Background(), r.BotID)
	if err != nil {
		return
	}
	what := firstOf(r.Summary, r.Title)
	reason := ""
	if r.Review != nil {
		reason = r.Review.Reason
	}
	_, _ = e.Notify.Notify(context.Background(), bot.ID, "Acorn stopped "+bot.Name, "It wanted to "+what+". "+reason, domain.StrPtr(r.ItemID))
}
