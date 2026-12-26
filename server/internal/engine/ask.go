package engine

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"acorn/internal/approvals"
	"acorn/internal/domain"
	"acorn/internal/runtime"
	"acorn/internal/store"
)

// What the engine does for approval cards besides asking: it says whether a
// turn still runs, tells a bot about an answer that came after its call gave
// up, and gives an ended request back to the bot ("Ask again").

// TurnAlive reports whether a turn runs and was not stopped.
func (e *Engine) TurnAlive(turnID string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, a := range e.actors {
		a.mu.Lock()
		alive := a.turn != nil && a.turn.id == turnID && !a.turn.cancelled
		a.mu.Unlock()
		if alive {
			return true
		}
	}
	return false
}

// LateDecision tells a bot what the user answered when the call that asked
// no longer waits. It goes to the session that asked.
func (e *Engine) LateDecision(r domain.ApprovalRequest, d approvals.Decision) {
	e.tellSession(r, &input{kind: domain.TurnBySystem, message: message{text: lateText(r, d), attachments: d.Attachments}})
}

// tellSession gives in to the session that a request came from.
func (e *Engine) tellSession(r domain.ApprovalRequest, in *input) {
	ctx := context.Background()
	p, err := e.placeOf(ctx, r.ThreadID)
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			e.Log.Error("engine: give the bot word of a request", "request", r.ID, "err", err)
		}
		return // the place is gone, and nobody waits for the answer there
	}
	switch {
	case p.task != nil:
		e.lateToTask(ctx, p.task.ID, in)
	case p.group != nil && !p.group.Has(r.BotID):
	default:
		e.actorFor(p.session(r.BotID)).enqueue(in)
	}
}

// lateToTask gives a background task an answer that came late. A task that
// ended meanwhile goes on with it.
func (e *Engine) lateToTask(ctx context.Context, id string, in *input) {
	e.tasks.mu.Lock()
	t, err := e.Store.Task(ctx, id)
	if err != nil || t.Kind == domain.TaskCommand || e.workerThere(ctx, t) != nil {
		e.tasks.mu.Unlock()
		return
	}
	if t.State == domain.TaskRunning {
		in.kind, in.taskFollowUp, in.taskPrompt = domain.TurnByTask, true, t.Prompt
		e.actorFor(domain.TaskSession(t.WorkerID, t.ID)).enqueue(in)
		e.tasks.mu.Unlock()
		return
	}
	if t.Ended() {
		if err := e.reopenForOwnerLocked(ctx, &t); err != nil {
			e.Log.Error("engine: start a task again for a late answer", "task", t.ID, "err", err)
			e.tasks.mu.Unlock()
			return
		}
	}
	e.tasks.with(t.ID, func(l *taskLive) {
		if l.late != nil {
			in.text = l.late.text + "\n\n" + in.text
			in.attachments = append(l.late.attachments, in.attachments...)
		}
		l.late = in
	})
	e.tasks.mu.Unlock()
	e.dispatchTasks()
}

// askTaskAgain gives an ended request back to the background task that made
// it. A command never ran without the yes, so it starts again and asks anew.
func (e *Engine) askTaskAgain(ctx context.Context, t domain.Task, m MessageInput) error {
	if t.Kind == domain.TaskCommand {
		_, err := e.RetryTask(ctx, t.ID)
		return err
	}
	e.tasks.mu.Lock()
	cur, err := e.Store.Task(ctx, t.ID)
	if err != nil {
		e.tasks.mu.Unlock()
		return err
	}
	if !cur.Ended() {
		e.tasks.mu.Unlock()
		_, err := e.MessageTask(ctx, "", t.ID, m)
		return err
	}
	bg := context.WithoutCancel(ctx)
	if err = e.workerThere(ctx, cur); err == nil {
		_, err = e.writeTaskMessage(bg, cur, domain.Bot{}, m.Text, &m, true, taskQuoted{})
	}
	if err == nil {
		err = e.reopenForOwnerLocked(bg, &cur)
	}
	e.tasks.mu.Unlock()
	if err != nil {
		return err
	}
	e.dispatchTasks()
	return nil
}

func lateText(r domain.ApprovalRequest, d approvals.Decision) string {
	what := fmt.Sprintf("%q", domain.Truncate(r.Title, 300))
	var b strings.Builder
	switch {
	case r.Kind == approvals.KindQuestion && d.Allowed:
		fmt.Fprintf(&b, "Your question %s was still open when your tool call ended. The user has now answered: %s\n\nGo on with that answer.",
			what, AnswerText(r.Options, d))
	case r.Kind == approvals.KindQuestion:
		fmt.Fprintf(&b, "The user dismissed your question %s.", what)
	case r.Kind == approvals.KindSecretRequest && d.Allowed:
		fmt.Fprintf(&b, "The user has now saved the secret %s. You can use it by its name.", r.SecretRequest.Name)
	case r.OverruledBy != "":
		fmt.Fprintf(&b, "Acorn's safety check had stopped your action %s. The user has now looked at it and allowed it. It has not been done yet: if it is still needed, make exactly the same call again now. It then goes through once.", what)
	case d.Allowed:
		fmt.Fprintf(&b, "Your request %s was still open when your tool call ended. The user has now allowed it. It has not been done yet: make exactly the same call again now if it is still needed. It then goes through once without asking.", what)
	default:
		fmt.Fprintf(&b, "The user has now denied your request %s, which was still open when your tool call ended. Do not do it.", what)
	}
	if !d.Allowed && strings.TrimSpace(d.Answer) != "" {
		fmt.Fprintf(&b, " They wrote: %q", d.Answer)
	}
	return b.String()
}

// AnswerText is the user's answer to a question in words.
func AnswerText(opts []domain.ApprovalOption, d approvals.Decision) string {
	answer := d.Answer
	if len(d.Answers) == 0 {
		for _, o := range opts {
			if o.ID == d.Answer {
				answer = o.Name
			} else if rest, ok := strings.CutPrefix(d.Answer, o.ID+": "); ok {
				answer = o.Name + ": " + rest
			}
		}
	}
	if len(d.Attachments) > 0 {
		names := make([]string, len(d.Attachments))
		for i, a := range d.Attachments {
			names[i] = a.Name
		}
		if answer != "" {
			answer += "\n"
		}
		answer += "Attached: " + strings.Join(names, ", ")
	}
	return answer
}

// AttachmentBlocks turns uploads into what a model can read: pictures as
// pictures, other files as copies in the bot's folder.
func (e *Engine) AttachmentBlocks(ctx context.Context, bot domain.Bot, atts []domain.AttachmentRef) []runtime.ContentBlock {
	var out []runtime.ContentBlock
	for _, att := range atts {
		out = append(out, e.attachmentBlock(ctx, bot, att)...)
	}
	return out
}

// AskAgain gives an ended request back to the bot, as a message of the user
// in the thread where the card is: a chat, a side chat, a group or a
// background task.
func (e *Engine) AskAgain(ctx context.Context, id string) (domain.ApprovalRequest, error) {
	// The mark comes after the message, so that a message that could not be
	// sent can be sent again; the lock keeps two presses apart.
	e.askMu.Lock()
	defer e.askMu.Unlock()
	r, err := e.Store.ApprovalRequest(ctx, id)
	if err != nil {
		return r, err
	}
	if r.State != domain.ApprovalExpired && r.State != domain.ApprovalCancelled || r.AskedAgainAt != nil {
		return r, approvals.ErrNotEnded
	}
	bot, err := e.Store.Bot(ctx, r.BotID)
	if err != nil {
		return r, err
	}
	p, err := e.placeOf(ctx, r.ThreadID)
	if err != nil {
		return r, err
	}
	m := MessageInput{Text: askAgainText(r), Prepared: true}
	switch {
	case p.task != nil:
		err = e.askTaskAgain(ctx, *p.task, m)
	case p.group != nil:
		m.Text = "@" + bot.Handle + " " + m.Text
		_, err = e.SendGroupMessage(ctx, p.group.ID, m)
	case p.side != nil:
		_, err = e.MessageSide(ctx, p.side.ID, m)
	default:
		_, err = e.SendUserMessage(ctx, bot.ID, m)
	}
	if err != nil {
		return r, err
	}
	// The message is out: an app that hangs up now must not leave the button.
	if r, err = e.Store.MarkAskedAgain(context.WithoutCancel(ctx), id, domain.Now()); err != nil {
		return r, err
	}
	if r.ItemID != "" {
		if it, err := e.Store.Item(ctx, r.ItemID); err == nil {
			it.Data = domain.MustJSON(r)
			_ = e.Writer.Update(ctx, &it)
		}
	}
	return r, nil
}

func askAgainText(r domain.ApprovalRequest) string {
	ended := "ended before I could answer"
	if r.State == domain.ApprovalExpired {
		ended = "expired before I could answer"
	}
	// The user pressed "Ask again" to get the card back. A bot that only
	// answers "Do you still want this?" gives them nothing to press.
	const now = " The tool works, only my answer was missing. Do it now, with a new call: don't ask me in words first, the card is where I answer."
	switch r.Kind {
	case approvals.KindQuestion:
		return "Please ask me again with ask_user. Your question " + ended + ": " + domain.Truncate(r.Title, 500) + "\n\n" + strings.TrimSpace(now)
	case approvals.KindSecretRequest:
		if r.SecretRequest != nil {
			return "Please request the secret " + r.SecretRequest.Name + " again with secret_request. Your request " + ended + "." + now
		}
	}
	what := r.Summary
	if what == "" {
		what = r.Title
	}
	text := "Please try this again: " + approvals.LowerFirst(what)
	if r.Server == "acorn" && r.Tool != "" && r.Kind != approvals.KindSecret {
		text += " (" + r.Tool + ")"
	}
	text += ". Your request " + ended + "." + now
	if p := domain.Deref(r.Preview); p != "" && !strings.Contains(what, p) {
		text += "\n\n```\n" + strings.ReplaceAll(domain.Truncate(p, 1500), "```", "~~~") + "\n```"
	}
	return text
}
