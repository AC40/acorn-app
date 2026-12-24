package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"acorn/internal/approvals"
	"acorn/internal/domain"
	"acorn/internal/outside"
	"acorn/internal/runtime"
	"acorn/internal/tools"
	"acorn/internal/usage"
)

// The engine's half of the safety check (approvals/review.go): it knows what
// a turn works on and whose words that are, sees the bots' own web tools, and
// runs the reviewer.

// --- what a turn works on ---

const (
	reviewUserMessages = 6
	reviewMessageRunes = 1500
)

// TurnInfo describes a turn for the safety check. Without a turn it goes by
// the thread: a command that runs as a background task has no turn.
func (e *Engine) TurnInfo(ctx context.Context, botID, turnID, threadID string) approvals.TurnInfo {
	info := approvals.TurnInfo{Session: botID}
	bot, err := e.Store.Bot(ctx, botID)
	if a := e.actorOfTurn(turnID); a != nil {
		info.Session = a.key
		in := a.currentInput()
		if err != nil {
			bot, err = e.Store.Bot(ctx, a.botID)
		}
		if err == nil {
			info.BotName, info.Instructions, info.Folder = bot.Name, bot.Instructions, e.Files.HomeDir(bot.Handle)
		}
		thread := bot.ThreadID
		if a.groupID != "" {
			if g, err := e.Store.Group(ctx, a.groupID); err == nil {
				thread = g.ThreadID
			}
		}
		if a.taskID != "" {
			if t, err := e.Store.Task(ctx, a.taskID); err == nil {
				e.describeTask(ctx, &info, t)
				return info
			}
		}
		if in != nil {
			switch {
			case in.routine != nil:
				info.Job, info.JobFrom = fmt.Sprintf("Routine “%s”: %s", in.routine.Name, in.routine.Prompt), e.routineFrom(ctx, *in.routine)
			case in.kind == triggerBot:
				info.Job, info.JobFrom = in.text, approvals.JobOfBot
			case in.kind == triggerUser && in.source != nil && in.source.Kind == domain.SourceEmail:
				info.Job, info.JobFrom = "Answer an email that came in. Subject: "+in.source.Subject, "somebody who sent the bot an email"
			}
		}
		if a.side != "" && !a.isFront() {
			// It starts from the chat, and has a thread of its own.
			info.UserSaid = append(info.UserSaid, e.userSaid(ctx, thread)...)
			if r, err := e.Store.Side(ctx, a.side); err == nil {
				thread = r.ThreadID
			}
		}
		info.UserSaid = append(e.userSaid(ctx, thread), info.UserSaid...)
		info.Pressed, info.Seen, info.Label, info.Move = e.userPressed(ctx, thread), e.seenLink(ctx, thread), e.clickLabel(ctx, thread), e.mayMove(ctx, thread)
		info.Before = e.wroteBefore(ctx, thread)
		return info
	}
	if err == nil {
		info.BotName, info.Instructions, info.Folder = bot.Name, bot.Instructions, e.Files.HomeDir(bot.Handle)
	}
	if threadID != "" {
		if t, err := e.Store.TaskByThread(ctx, threadID); err == nil {
			info.Session = taskKey(t.WorkerID, t.ID)
			e.describeTask(ctx, &info, t)
			return info
		}
	}
	if err == nil {
		info.UserSaid, info.Pressed = e.userSaid(ctx, bot.ThreadID), e.userPressed(ctx, bot.ThreadID)
		info.Seen, info.Label, info.Move = e.seenLink(ctx, bot.ThreadID), e.clickLabel(ctx, bot.ThreadID), e.mayMove(ctx, bot.ThreadID)
		info.Before = e.wroteBefore(ctx, bot.ThreadID)
	}
	return info
}

// describeTask fills in the job of a background task and what the user wrote
// where it was started.
func (e *Engine) describeTask(ctx context.Context, info *approvals.TurnInfo, t domain.Task) {
	info.Job, info.JobFrom = t.Prompt, approvals.JobOfBot
	info.Seen, info.Label, info.Move = e.seenLink(ctx, t.ThreadID), e.clickLabel(ctx, t.ThreadID), e.mayMove(ctx, t.ThreadID)
	if t.Kind == domain.TaskCommand {
		info.Job = "Run this command in the background: " + t.Prompt
	}
	if t.StartedBy == "user" {
		info.JobFrom = approvals.JobOfUser
	}
	if t.Origin.RoutineID != "" {
		if r, err := e.Store.Routine(ctx, t.Origin.RoutineID); err == nil {
			if e.routineFrom(ctx, r) == approvals.JobOfUser {
				info.UserSaid = append(info.UserSaid, fmt.Sprintf("(Routine “%s”) %s", r.Name, domain.Truncate(r.Prompt, 2*reviewMessageRunes)))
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
	info.UserSaid = append(info.UserSaid, e.userSaid(ctx, thread)...)
	info.UserSaid = append(info.UserSaid, e.userSaid(ctx, t.ThreadID)...)
}

// routineFrom says whose words the prompt of a routine is. One that a bot
// made after it had read text of others is that bot's: the check or the user
// let it pass, but an address in it is none that the user wrote.
func (e *Engine) routineFrom(ctx context.Context, r domain.Routine) string {
	if r.CreatedBy == "bot" && e.Approvals != nil && e.Approvals.Marked(ctx, tools.RoutineMarks(r.ID)) {
		return approvals.JobOfBot
	}
	return approvals.JobOfUser
}

// userSaid lists the last messages the user wrote in a thread. Emails are
// not among them: anybody can write any sender on one. A message that Acorn
// wrote when the user pressed a button is in userPressed.
func (e *Engine) userSaid(ctx context.Context, threadID string) []string {
	return e.userMessages(ctx, threadID, false)
}

func (e *Engine) userPressed(ctx context.Context, threadID string) []string {
	return e.userMessages(ctx, threadID, true)
}

func (e *Engine) userMessages(ctx context.Context, threadID string, prepared bool) []string {
	if threadID == "" {
		return nil
	}
	items, err := e.Store.ItemsByKind(ctx, threadID, []string{domain.KindUserMessage}, 0, reviewUserMessages)
	if err != nil {
		return nil
	}
	var out []string
	for _, it := range items {
		in, ok := inputFromItem(ctx, e.Store, it)
		if !ok || in.source != nil && in.source.Kind == domain.SourceEmail || in.prepared != prepared {
			continue
		}
		text := strings.TrimSpace(in.text)
		for _, a := range in.attachments {
			text += "\n[attached: " + a.Name + "]"
		}
		if text != "" {
			out = append(out, domain.Truncate(text, reviewMessageRunes))
		}
	}
	return out
}

// wroteBefore is what the bot wrote just before the last message of the user.
func (e *Engine) wroteBefore(ctx context.Context, threadID string) func() string {
	return func() string {
		last, err := e.Store.ItemsByKind(ctx, threadID, []string{domain.KindUserMessage}, 0, 1)
		if err != nil || len(last) == 0 {
			return ""
		}
		l, err := e.Store.ItemsByKind(ctx, threadID, []string{domain.KindUserMessage, domain.KindAssistantMessage}, last[0].Seq, 1)
		if err != nil || len(l) == 0 || l[0].Kind != domain.KindAssistantMessage {
			return ""
		}
		return domain.Deref(l[0].Text)
	}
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
	if s == nil {
		return
	}
	mark := func(kind, label string) {
		s.MarkSession(ctx, a.key, outside.Source{Kind: kind, Label: label, BotID: bot.ID, TurnID: turnID})
	}
	if a.beside != "" && a.rt == nil && in.kind == triggerRoutine && in.again == nil {
		s.ClearMarks(ctx, a.key) // the run starts with an empty memory
	}
	if a.e.Memory != nil {
		// Each turn, because a mark ends and the prompt stays.
		by, err := a.e.Memory.Others(ctx, bot.ID)
		if err != nil {
			by = []string{"others"} // the safe side
		}
		for _, who := range by {
			mark("memory", "What it remembers from "+who)
		}
	}
	if in.again != nil {
		a.markAgain(ctx, bot, in.again.Turns, mark)
	}
	if a.isFront() && a.rt == nil {
		s.ClearMarks(ctx, a.key) // it starts anew; the chat has kept its marks
	}
	if a.side != "" {
		a.markSideQuestion(ctx, bot)
	}
	if in.kind == triggerRoutine && in.routine != nil {
		s.PassMarks(ctx, tools.RoutineMarks(in.routine.ID), a.key, bot.ID)
		if a.beside != "" && in.routine.Remembers() {
			if l, err := a.e.Store.RoutineReports(ctx, in.routine.ID, 1); err != nil || len(l) > 0 {
				s.MarkKept(ctx, a.key, outside.Source{Kind: "history", Label: "Earlier reports of “" + in.routine.Name + "”", BotID: bot.ID, TurnID: turnID})
			}
		}
	}
	a.markRead(ctx, bot, in, turnID)
	if in.runID != "" && in.kind == triggerRoutine {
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
			if len(outside.Senders([]string{in.eventFrom})) > 0 {
				mark("mail", in.eventFrom)
			}
		}
	}
	if in.kind == triggerTaskResults {
		for _, t := range in.results {
			s.PassMarks(ctx, taskKey(t.WorkerID, t.ID), a.key, bot.ID)
		}
	}
	if a.groupID != "" {
		// It reads what the other members wrote in the group.
		if g, err := a.e.Store.Group(ctx, a.groupID); err == nil {
			for _, m := range g.MemberIDs {
				s.PassMarks(ctx, actorKey(m, g.ID), a.key, bot.ID)
			}
		}
	}
}

// markRead marks a session for the message itself: a mail, a file, a text
// that the user only passed on with a button. It also covers a message that
// joins a running turn.
func (a *actor) markRead(ctx context.Context, bot domain.Bot, in *input, turnID string) {
	s := a.e.Approvals
	if s == nil {
		return
	}
	mark := func(kind, label string) {
		s.MarkSession(ctx, a.key, outside.Source{Kind: kind, Label: label, BotID: bot.ID, TurnID: turnID})
	}
	if in.source != nil && in.source.Kind == domain.SourceEmail {
		mark("mail", "Email from "+firstOf(in.source.FromAddress, in.source.From, "somebody"))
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
	if s := a.e.Approvals; s != nil {
		for _, b := range a.e.besideActors(bot.ID) {
			s.PassMarks(ctx, b.key, a.key, bot.ID)
		}
		a.markFronts(ctx, bot)
	}
}

// markTool notes what the brain's own tools read. Acorn cannot wrap their
// results (they never pass through it), but it sees the call. A mark is set
// when the call starts, so nothing the result says can come first.
//
// A call counts once it has ended, or when the turn ends while it runs (an
// output alone says nothing: some agents describe a call there that has not
// started): before that its own address would mark the session, and the check
// of a first push would speak of a page nobody has read.
func (h *turnHost) markTool(d domain.ToolCallData, ended bool) {
	if h.refused[d.ToolCallID] || !(ended || d.Status == "completed" || d.Status == "failed") {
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
	if s == nil || domain.Deref(d.Server) != "" {
		return // Acorn's tools and the connections mark for themselves
	}
	sources := outsideOf(d)
	if bot, err := a.e.Store.Bot(a.ctx, a.botID); err == nil {
		sources = append(sources, keptIn(a.e.changedFiles(a.ctx, bot, d))...)
	}
	for _, src := range sources {
		if seen[src.Label] {
			continue
		}
		if seen != nil {
			seen[src.Label] = true
		}
		src.BotID, src.TurnID = a.botID, turnID
		s.MarkSession(context.WithoutCancel(a.ctx), a.key, src)
	}
}

var (
	urlInText = regexp.MustCompile(`https?://[^\s'"<>|)\\]+`)
	// fetches are programs that bring text from elsewhere.
	fetches = regexp.MustCompile(`(^|[\s;&|(/])(curl|wget|http|https|gh|git\s+(clone|pull|fetch)|ssh|scp|rsync|sftp|aws|gcloud|lynx|w3m|yt-dlp|npx|uvx|pip|npm|pnpm|himalaya|mutt)(\s|$)`)
)

// outsideOf lists the sources a tool call of the brain reads from.
func outsideOf(d domain.ToolCallData) []outside.Source {
	subject := previewOf(d)
	host := func(raw string) string {
		if u, err := url.Parse(raw); err == nil {
			return strings.ToLower(u.Hostname())
		}
		return ""
	}
	var out []outside.Source
	switch d.Kind {
	case "fetch":
		label := host(subject)
		if label == "" {
			label = "A web search"
		}
		out = append(out, outside.Source{Kind: "web", Label: label})
	case "execute":
		urls := urlInText.FindAllString(subject, 5)
		for _, u := range urls {
			if h := host(u); h != "" && h != "localhost" && h != "127.0.0.1" {
				out = append(out, outside.Source{Kind: "web", Label: h})
			}
		}
		if len(out) == 0 && fetches.MatchString(subject) {
			out = append(out, outside.Source{Kind: "web", Label: "A command that reads from the network"})
		}
	case "read":
		for _, dir := range []string{"/uploads/", "/Downloads/", "/downloads/"} {
			if strings.Contains(subject, dir) {
				out = append(out, outside.Source{Kind: "file", Label: "File “" + path.Base(subject) + "”"})
				break
			}
		}
	}
	if len(out) == 0 && strings.Contains(strings.ToLower(d.Title), "web search") {
		out = append(out, outside.Source{Kind: "web", Label: "A web search"})
	}
	return out
}

// checked notes at the step in the thread why the safety check let it pass.
func (e *Engine) checked(req approvals.Request, rev domain.ApprovalReview) {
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
	for i := len(h.toolOrder) - 1; i >= 0; i-- {
		it := h.tools[h.toolOrder[i]]
		var d domain.ToolCallData
		if it == nil || json.Unmarshal(it.Data, &d) != nil || d.Checked != "" || d.Status == "completed" || d.Status == "failed" {
			continue
		}
		same := req.Tool != "" && domain.Deref(d.Tool) == req.Tool || req.Tool == "" && (previewOf(d) == req.Preview || d.Title == req.Title)
		if same {
			d.Checked = rev.Reason
			it.Data = domain.MustJSON(d)
			_ = e.Writer.Update(h.bg(), it)
			return
		}
	}
}

// --- the reviewer ---

const (
	// reviewers is how many checks run at the same time.
	reviewers = 4
	// warmTime is how long a reviewer that nobody needed stays ready.
	warmTime = 10 * time.Minute
)

type reviewer struct {
	rt    runtime.Runtime
	host  *reviewHost
	brain runtime.Brain
	since time.Time
}

type reviewPool struct {
	mu    sync.Mutex
	warm  map[string]*reviewer
	busy  map[string]bool // a session for this brain is being opened
	slots chan struct{}
}

// reviewHost gives a reviewer nothing: no tool of it is allowed.
type reviewHost struct {
	mu    sync.Mutex
	usage *runtime.Usage
	tool  string // a tool the reviewer started: its answer does not count
}

func (h *reviewHost) Emit(ev runtime.Event) {
	if t, ok := ev.(runtime.ToolCall); ok {
		h.mu.Lock()
		h.tool = firstOf(h.tool, t.Title, t.Kind, "a tool")
		h.mu.Unlock()
	}
	if u, ok := ev.(runtime.Usage); ok {
		h.mu.Lock()
		if h.usage == nil {
			h.usage = &runtime.Usage{}
		}
		h.usage.Add(u)
		h.mu.Unlock()
	}
}

func (h *reviewHost) RequestPermission(_ context.Context, req runtime.PermissionRequest) runtime.PermissionDecision {
	return pickOption(req.Options, false, false)
}

// reviewBrain is what runs the check for a bot: the user's choice, else a
// small model of the bot's own brain.
func (e *Engine) reviewBrain(ctx context.Context, botID string) (runtime.Brain, error) {
	if b := e.Approvals.SafetySettings(ctx).Brain; b != nil && e.CanRun(*b) {
		return *b, nil
	}
	bot, err := e.Store.Bot(ctx, botID)
	if err != nil {
		return runtime.Brain{}, err
	}
	if e.cfg.SmallBrain != nil {
		return e.cfg.SmallBrain(ctx, e.workingBrain(ctx, bot)), nil
	}
	return e.workingBrain(ctx, bot), nil
}

func reviewKey(b runtime.Brain) string {
	return domain.HarnessKey(b) + ":" + b.Model + ":" + fmt.Sprint(b.Options)
}

func (e *Engine) openReviewer(ctx context.Context, b runtime.Brain) (*reviewer, error) {
	return e.openBare(ctx, b, approvals.ReviewSystem)
}

// openBare opens a session that can only answer: no tools, no home of a bot.
func (e *Engine) openBare(ctx context.Context, b runtime.Brain, system string) (*reviewer, error) {
	f := e.factoryFor(b)
	if f == nil {
		return nil, ErrNoRuntime
	}
	rt, err := f.New(b)
	if err != nil {
		return nil, err
	}
	dir := e.cfg.ReviewDir
	if dir == "" {
		dir = filepath.Join(os.TempDir(), "acorn-review")
	}
	home := filepath.Join(dir, "home")
	if err := os.MkdirAll(home, 0o700); err != nil {
		return nil, err
	}
	cfg := runtime.SessionConfig{BotID: "review", BotHandle: "review", Brain: b, WorkDir: home, Bare: true,
		SystemPrompt: system, Env: map[string]string{"HOME": home, "PATH": os.Getenv("PATH")}}
	if e.cfg.Sandbox != nil {
		cfg.Wrap = e.cfg.Sandbox(dir)
	}
	h := &reviewHost{}
	if _, _, err := rt.Open(ctx, cfg, h); err != nil {
		_ = rt.Close()
		return nil, err
	}
	return &reviewer{rt: rt, host: h, brain: b, since: time.Now()}, nil
}

// WarmReviewer opens a session for the next check, because an agent needs
// some seconds to start.
func (e *Engine) WarmReviewer(botID string) {
	ctx := e.runCtx()
	if ctx == nil {
		return
	}
	b, err := e.reviewBrain(ctx, botID)
	if err != nil || b.Kind != "acp" {
		return // an API answers at once
	}
	key := reviewKey(b)
	p := &e.reviews
	p.mu.Lock()
	if r := p.warm[key]; r != nil && time.Since(r.since) < warmTime/2 || p.busy[key] {
		p.mu.Unlock()
		return
	}
	if p.busy == nil {
		p.busy, p.warm = map[string]bool{}, map[string]*reviewer{}
	}
	p.busy[key] = true
	p.mu.Unlock()
	e.wg.Add(1)
	go func() {
		defer e.wg.Done()
		octx, cancel := context.WithTimeout(ctx, time.Minute)
		r, err := e.openReviewer(octx, b)
		cancel()
		p.mu.Lock()
		delete(p.busy, key)
		var old *reviewer
		if err == nil {
			old, p.warm[key] = p.warm[key], r
		}
		p.mu.Unlock()
		if err != nil {
			if ctx.Err() == nil {
				e.Log.Warn("engine: get the safety check ready", "brain", BrainLabel(b), "err", err)
			}
			return
		}
		if old != nil {
			_ = old.rt.Close()
		}
		time.AfterFunc(warmTime, func() { e.dropReviewer(key, r) })
	}()
}

func (e *Engine) dropReviewer(key string, r *reviewer) {
	e.reviews.mu.Lock()
	mine := e.reviews.warm[key] == r
	if mine {
		delete(e.reviews.warm, key)
	}
	e.reviews.mu.Unlock()
	if mine {
		_ = r.rt.Close()
	}
}

func (e *Engine) closeReviewers() {
	e.reviews.mu.Lock()
	warm := e.reviews.warm
	e.reviews.warm = nil
	e.reviews.mu.Unlock()
	for _, r := range warm {
		_ = r.rt.Close()
	}
}

// AskReviewer puts one question to the reviewer of a bot, in a session that
// is used once: nothing of an earlier check can touch the next one.
func (e *Engine) AskReviewer(ctx context.Context, botID, system, prompt string) (answer, model string, err error) {
	b, err := e.reviewBrain(ctx, botID)
	if err != nil {
		return "", "", err
	}
	model = BrainLabel(b)
	select {
	case e.reviews.slots <- struct{}{}:
		defer func() { <-e.reviews.slots }()
	case <-ctx.Done():
		return "", model, ctx.Err()
	}
	key := reviewKey(b)
	e.reviews.mu.Lock()
	r := e.reviews.warm[key]
	delete(e.reviews.warm, key)
	e.reviews.mu.Unlock()
	if r == nil {
		if r, err = e.openReviewer(ctx, b); err != nil {
			return "", model, err
		}
	}
	defer func() {
		// Closing an agent takes a moment; the bot need not wait for it.
		go r.rt.Close()
		e.WarmReviewer(botID)
	}()
	if b.Kind == "acp" && !strings.HasPrefix(b.AgentID, "claude") {
		prompt = system + "\n\n" + prompt // not every agent takes a system prompt
	}
	res, err := r.rt.Prompt(ctx, runtime.PromptRequest{Content: []runtime.ContentBlock{{Type: "text", Text: prompt}}})
	r.host.mu.Lock()
	u, tool := r.host.usage, r.host.tool
	r.host.mu.Unlock()
	if u != nil && e.Usage != nil {
		u.Source = "review"
		ev := usage.Event{At: e.cfg.Now(), BotID: botID, Brain: b, Usage: *u}
		if bot, err := e.Store.Bot(context.WithoutCancel(ctx), botID); err == nil {
			ev.BotName = bot.Name
		}
		e.Usage.Record(context.WithoutCancel(ctx), ev)
	}
	if err != nil {
		return "", model, err
	}
	if res.StopReason == runtime.StopCancelled {
		return "", model, errors.New("the check was stopped")
	}
	if tool != "" {
		// Some agents read and search without asking. What they found could
		// have steered the answer, so a person decides.
		return "", model, fmt.Errorf("the check used a tool (%s) instead of only judging", domain.Truncate(tool, 80))
	}
	return res.FinalText, model, nil
}

func (e *Engine) runCtx() context.Context {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.ctx == nil || e.ctx.Err() != nil {
		return nil
	}
	return e.ctx
}

// --- what the user hears ---

// blocked tells the user that the check stopped something, when nobody may
// be looking: in the chat they see the card.
func (e *Engine) blocked(r domain.ApprovalRequest) {
	if e.Notify == nil {
		return
	}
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
