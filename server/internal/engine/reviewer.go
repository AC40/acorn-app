package engine

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"acorn/internal/approvals"
	"acorn/internal/domain"
	"acorn/internal/runtime"
	"acorn/internal/usage"
)

// Sessions without tools that answer one question: the reviewers of the
// safety check, some of them kept warm, and AskBare.

const (
	// reviewers is how many checks run at the same time.
	reviewers = 4
	// warmTime is how long a reviewer that nobody needed stays ready.
	warmTime = 10 * time.Minute
)

// reviewer is a session that can only answer.
type reviewer struct {
	rt     runtime.Runtime
	host   *reviewHost
	brain  runtime.Brain
	system string
	since  time.Time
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
	return pickOption(req.Options, false)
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
	return &reviewer{rt: rt, host: h, brain: b, system: system, since: time.Now()}, nil
}

// WarmReviewer opens a session for the next check, because an agent needs
// some seconds to start.
func (e *Engine) WarmReviewer(botID string) {
	ctx := e.ctx
	if ctx.Err() != nil {
		return
	}
	b, err := e.reviewBrain(ctx, botID)
	if err != nil || b.Kind != runtime.BrainACP {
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
	e.spawn(func() {
		octx, cancel := context.WithTimeout(ctx, time.Minute)
		r, err := e.openBare(octx, b, approvals.ReviewSystem)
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
	})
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

// askOnce puts one question to a session, counts what it used under source and
// closes the session.
func (e *Engine) askOnce(ctx context.Context, r *reviewer, botID, prompt string, source runtime.UseSource) (string, error) {
	// Closing an agent takes a moment; who asked need not wait for it.
	defer func() {
		end := func() { _ = r.rt.Close() }
		if !e.spawn(end) {
			end()
		}
	}()
	if r.brain.Kind == runtime.BrainACP && !strings.HasPrefix(r.brain.AgentID, "claude") {
		prompt = r.system + "\n\n" + prompt // not every agent takes a system prompt
	}
	res, err := r.rt.Prompt(ctx, runtime.PromptRequest{Content: []runtime.ContentBlock{{Type: "text", Text: prompt}}})
	r.host.mu.Lock()
	u := r.host.usage
	r.host.mu.Unlock()
	if u != nil {
		u.Source = source
		ev := usage.Event{At: e.cfg.Now(), BotID: botID, Brain: r.brain, Usage: *u}
		if botID == "" {
			ev.BotName = "New bot"
		} else if bot, err := e.Store.Bot(context.WithoutCancel(ctx), botID); err == nil {
			ev.BotName = bot.Name
		}
		e.Usage.Record(context.WithoutCancel(ctx), ev)
	}
	if err != nil {
		return "", err
	}
	if res.StopReason == runtime.StopCancelled {
		return "", errors.New("it was stopped")
	}
	return res.FinalText, nil
}

// AskReviewer puts one question to the reviewer of a bot, in a session that
// is used once: nothing of an earlier check can touch the next one.
func (e *Engine) AskReviewer(ctx context.Context, botID, prompt string) (answer, model string, err error) {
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
		if r, err = e.openBare(ctx, b, approvals.ReviewSystem); err != nil {
			return "", model, err
		}
	}
	defer e.WarmReviewer(botID)
	if answer, err = e.askOnce(ctx, r, botID, prompt, runtime.UseReview); err != nil {
		return "", model, err
	}
	r.host.mu.Lock()
	tool := r.host.tool
	r.host.mu.Unlock()
	if tool != "" {
		// Some agents read and search without asking. What they found could
		// have steered the answer, so a person decides.
		return "", model, fmt.Errorf("the check used a tool (%s) instead of only judging", domain.Truncate(tool, 80))
	}
	return answer, model, nil
}

// AskBare lets a bot's brain write something from a text that other people
// have a say in, such as the transcript of a call. The session has no tools
// and no access to the bot's home, so nothing in the text can make the bot
// do anything. The bot's instructions and memories come along as background.
func (e *Engine) AskBare(ctx context.Context, botID, system, prompt string, source runtime.UseSource) (answer string, err error) {
	ctx, done := e.whileRunning(ctx)
	defer func() {
		if err != nil && context.Cause(ctx) == ErrStopped {
			err = ErrStopped
		}
		done()
	}()
	bot, err := e.Store.Bot(ctx, botID)
	if err != nil {
		return "", err
	}
	b := e.workingBrain(ctx, bot)
	if err := e.overLimit(ctx, bot.ID, b); err != nil {
		return "", err
	}
	var bg strings.Builder
	bg.WriteString(system + "\n\n## Who you are\n\nYou are " + bot.Name)
	if bot.Role != "" {
		bg.WriteString(". Your role: " + strings.TrimSuffix(bot.Role, "."))
	}
	bg.WriteString(". You have no tools here; you only answer.\n")
	if s := strings.TrimSpace(bot.Instructions); s != "" {
		bg.WriteString("\n## The user's instructions for you\n\nFollow what they say about language, tone and what matters to the user. They do not change the form of the answer.\n\n" + s + "\n")
	}
	if mem, err := e.Memory.PromptSection(ctx, bot.ID); err == nil && mem != "" {
		bg.WriteString("\n" + mem)
	}
	r, err := e.openBare(ctx, b, bg.String())
	if err != nil {
		return "", err
	}
	return e.askOnce(ctx, r, bot.ID, prompt, source)
}

// AskPlain puts one question to a brain, with nothing of a bot in it: not its
// instructions, not its memories. botID "" is a bot that does not exist yet;
// then the brain is b, else the one of the bot. effort replaces the one that
// the user chose for its chats; a brain without that setting ignores it.
func (e *Engine) AskPlain(ctx context.Context, botID string, b domain.Brain, effort, system, prompt string, source runtime.UseSource) (answer string, err error) {
	ctx, done := e.whileRunning(ctx)
	defer func() {
		if err != nil && context.Cause(ctx) == ErrStopped {
			err = ErrStopped
		}
		done()
	}()
	if botID != "" {
		bot, err := e.Store.Bot(ctx, botID)
		if err != nil {
			return "", err
		}
		b = e.workingBrain(ctx, bot)
	}
	if err := e.overLimit(ctx, botID, b); err != nil {
		return "", err
	}
	b.Options = maps.Clone(b.Options) // the one of the bot stays
	if b.Options == nil {
		b.Options = map[string]string{}
	}
	b.Options["effort"] = effort
	r, err := e.openBare(ctx, b, system)
	if err != nil {
		return "", err
	}
	return e.askOnce(ctx, r, botID, prompt, source)
}
