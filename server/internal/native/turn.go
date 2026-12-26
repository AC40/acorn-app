package native

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"acorn/internal/runtime"
)

// maxSteps caps the model calls of a turn.
const maxSteps = 100

// Prompt implements runtime.Runtime.
func (r *Runtime) Prompt(ctx context.Context, req runtime.PromptRequest) (runtime.TurnResult, error) {
	r.mu.Lock()
	if r.running {
		r.mu.Unlock()
		return runtime.TurnResult{}, errors.New("native: a turn is already running")
	}
	ctx, cancel := context.WithCancel(ctx)
	r.cancel, r.running, r.accepting = cancel, true, true
	r.history = append(r.history, r.userMessage(req))
	r.mu.Unlock()
	defer func() {
		cancel()
		r.mu.Lock()
		r.accepting = false
		r.mu.Unlock()
		// Steered messages the turn did not reach (it was stopped, or it
		// failed) stay in the history: the next turn reads them.
		r.injectSteers()
		r.mu.Lock()
		r.running, r.cancel = false, nil
		r.mu.Unlock()
	}()
	t := turn{r: r}
	stop, err := t.run(ctx)
	r.host.Emit(t.usage) // also after an error: the calls before it were paid for
	return runtime.TurnResult{StopReason: stop, FinalText: t.final}, err
}

// turn is one run of the loop: ask the model, run its tools, ask again.
type turn struct {
	r      *Runtime
	usage  runtime.Usage
	final  string // the last text for the user
	failed bool   // a tool ran and failed
	look   lastLook
}

func (t *turn) run(ctx context.Context) (stop string, err error) {
	r := t.r
	for range maxSteps {
		r.injectSteers()
		// A turn whose cost nobody knows is not counted, and not stopped. The
		// first call was allowed by the engine.
		if t.usage.CostKnown && r.opts.MaySpend != nil {
			if err := r.opts.MaySpend(ctx, r.cfg.BotID, t.usage.CostUSD); err != nil {
				return runtime.StopEndTurn, err
			}
		}
		r.compactWhenFull(ctx)
		resp, err := r.opts.Provider.Chat(ctx, ChatRequest{
			Model: r.model, System: r.system(), Messages: t.messages(), Tools: r.toolDefs(), Effort: r.effort, OneShot: r.cfg.Bare,
		}, t.show)
		r.addUsage(&t.usage, resp.Usage)
		if err == nil && t.look.saysDone(resp.Message) {
			t.look.held = nil
			if t.look.open {
				return runtime.StopEndTurn, nil // the answer that the user has stands
			}
			// The model did more work after its answer and then only said
			// ALL_DONE: the user still needs to hear how it ended.
			t.look.holding = false
			t.add(resp.Message)
			t.add(userText(lastLookAnswerPrompt))
			continue
		}
		t.release()
		if err != nil {
			if ctx.Err() == nil {
				return runtime.StopEndTurn, err
			}
			if text := resp.Message.TextOf(); strings.TrimSpace(text) != "" {
				// Without tool calls, which would need results.
				t.add(Message{Role: "assistant", Parts: []Part{{Type: "text", Text: text + "\n\n[interrupted]"}}})
				t.final = text
			}
			return runtime.StopCancelled, nil
		}
		t.usage.ContextTokens = resp.Usage.InputTokens + resp.Usage.OutputTokens
		t.usage.ContextWindow = r.window()
		// The guessed window is good enough to decide when to compact, but it
		// is not shown to the user as a fact.
		r.host.Emit(runtime.Context{Tokens: t.usage.ContextTokens, Window: r.known})
		t.add(resp.Message)
		if text := strings.TrimSpace(resp.Message.TextOf()); text != "" {
			t.final = text
		}
		if uses := resp.Message.ToolUses(); len(uses) > 0 {
			results, failed := r.runTools(ctx, uses, resp.StopReason == "max_tokens")
			t.failed = t.failed || failed
			for _, u := range r.takeToolUse() {
				r.addUsage(&t.usage, u)
			}
			t.add(Message{Role: "user", Parts: results})
			if ctx.Err() != nil {
				return runtime.StopCancelled, nil
			}
			continue
		}
		if resp.StopReason == "refusal" {
			return runtime.StopRefusal, nil
		}
		if ctx.Err() == nil && r.endOrSteer() {
			continue // the user steered: the model answers that in this turn
		}
		if resp.StopReason == "max_tokens" {
			return runtime.StopMaxTokens, nil
		}
		if !t.failed || t.look.asked || ctx.Err() != nil {
			return runtime.StopEndTurn, nil
		}
		t.look = lastLook{asked: true, open: true, holding: true}
	}
	return runtime.StopMaxTurnRequests, nil
}

// messages is what the next call sends.
func (t *turn) messages() []Message {
	msgs := t.r.messages()
	if t.look.open {
		msgs = append(msgs, userText(lastLookPrompt))
	}
	return msgs
}

// add puts a message into the history. When the model did something about the
// question of the last look, the question goes in before it.
func (t *turn) add(m Message) {
	if t.look.open {
		t.look.open = false
		t.r.add(userText(lastLookPrompt))
	}
	t.r.add(m)
}

// show passes a piece of the answer on to the user.
func (t *turn) show(ev StreamEvent) {
	d := runtime.TextDelta{Channel: "message", Text: ev.Text}
	if ev.Type == "thinking" {
		d.Channel = "thought"
	}
	if t.look.holding {
		t.look.held = append(t.look.held, d)
		return
	}
	t.r.host.Emit(d)
}

func (t *turn) release() {
	for _, d := range t.look.held {
		t.r.host.Emit(d)
	}
	t.look.held = nil
}

// lastLook is the one hidden question "is anything left to try?" that the model
// gets when it wants to end a turn in which a tool failed.
type lastLook struct {
	asked bool // at most once in a turn
	// open: the model has done nothing about the question so far. Until then the
	// question is not in the history, and an answer of ALL_DONE leaves no trace.
	open bool
	// From the question on, the text of each model call is held back until the
	// call is over, because ALL_DONE is not for the user.
	holding bool
	held    []runtime.TextDelta
}

func (l *lastLook) saysDone(m Message) bool {
	return l.holding && len(m.ToolUses()) == 0 && strings.Contains(m.TextOf(), lastLookDone)
}

// lastLookDone is the model's answer to the last look when nothing is left.
const lastLookDone = "ALL_DONE"

// lastLookPrompt is put to the model once, when it wants to end a turn in
// which a tool call failed. Weaker models tend to report the first obstacle
// and stop; the question makes them look for another way first. The user
// sees neither the question nor an ALL_DONE answer.
const lastLookPrompt = `[Check from Acorn. The user does not see this message or a reply of ` + lastLookDone + `.]

In this turn at least one command or tool call failed. Read the user's request once more.

- If every part of it is done and checked, reply with only: ` + lastLookDone + `
- If a part is not done and you have tried what can be tried, and your answer already says exactly what blocks it, reply with only: ` + lastLookDone + `
- If a way is left that you have not tried, take it now: look one level above what is missing (the folder, the index of the URL), read --help, the README or the script itself, run the step that has to come first, use another tool or source. Do not make up missing input. Then give the user the result.

An action that the user denied stays denied.`

// lastLookAnswerPrompt asks for the answer when the model worked on after
// the last look and then only said ALL_DONE.
const lastLookAnswerPrompt = `[Check from Acorn. The user does not see this message.]

You did more work after your last answer to the user, so that answer is out of date. Write the answer for the user now: what is done, and the result they asked for. The user sees this next message. Do not write ` + lastLookDone + `.`

// announce shows a call in the thread before it runs.
func (r *Runtime) announce(u Part) runtime.ToolCall {
	// The answer can end in the middle of a call (max_tokens). What is no JSON
	// must not go on: it cannot be stored.
	if !json.Valid(u.Input) {
		u.Input = json.RawMessage("{}")
	}
	ev := runtime.ToolCall{ID: u.ToolID, Title: u.ToolName, Kind: "other", Status: "pending", Input: u.Input}
	if t := r.byName[u.ToolName]; t != nil {
		ev.Kind, ev.Server, ev.Tool = t.kind, t.server, t.name
		if title := t.title(u.Input); strings.TrimSpace(title) != "" {
			ev.Title = title
		}
	}
	r.host.Emit(ev)
	return ev
}

// runTool runs one call that was announced. failed is about a call that ran:
// one that was denied, stopped or cut off is no reason to look for another way.
func (r *Runtime) runTool(ctx context.Context, u Part, ev runtime.ToolCall, truncated bool) (res toolResult, failed bool) {
	t := r.byName[u.ToolName]
	refused := ""
	switch {
	case t == nil:
		refused = "Unknown tool " + u.ToolName
	case ctx.Err() != nil: // it waited for its turn (parallel.go)
		refused = "Cancelled by the user."
	case truncated || !json.Valid(u.Input):
		refused = "The tool input was cut off or is not valid JSON. Send the call again with complete input."
	case t.ask:
		refused = r.askFor(ctx, t.def.Name, ev)
	}
	if refused != "" {
		r.host.Emit(runtime.ToolCall{ID: u.ToolID, Status: "failed", Output: refused})
		return toolResult{Text: refused, IsError: true}, false
	}
	r.host.Emit(runtime.ToolCall{ID: u.ToolID, Status: "in_progress"})
	res = r.runStoppable(ctx, t, u)
	done := runtime.ToolCall{ID: u.ToolID, Status: "completed", Output: res.Text, Diff: res.Diff, Locations: res.Locs}
	if res.IsError {
		done.Status = "failed"
	}
	r.host.Emit(done)
	return res, res.IsError && ctx.Err() == nil
}

// askFor asks the user whether a call may run. It returns what the model gets
// to hear when it may not ("" = it may).
func (r *Runtime) askFor(ctx context.Context, name string, call runtime.ToolCall) string {
	if r.isAllowed(name) {
		return ""
	}
	d := r.host.RequestPermission(ctx, runtime.PermissionRequest{
		ToolCall: call,
		Options: []runtime.PermissionOption{
			{ID: "allow_once", Name: "Allow", Kind: "allow_once"},
			{ID: "allow_always", Name: "Always allow " + name, Kind: "allow_always"},
			{ID: "reject_once", Name: "Deny", Kind: "reject_once"},
		},
	})
	switch {
	case d.Cancelled || ctx.Err() != nil:
		return "Cancelled by the user."
	case d.OptionID == "allow_always":
		r.mu.Lock()
		r.allowed[name] = true
		r.mu.Unlock()
		return ""
	case d.OptionID == "allow_once":
		return ""
	}
	return denialText(d)
}

func (r *Runtime) isAllowed(name string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.allowed[name]
}
