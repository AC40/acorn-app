package native

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"acorn/internal/runtime"
)

const maxSteps = 100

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
		r.injectSteers()
		r.mu.Lock()
		r.running, r.cancel = false, nil
		r.mu.Unlock()
	}()
	t := turn{r: r}
	stop, err := t.run(ctx)
	r.host.Emit(t.usage)
	return runtime.TurnResult{StopReason: stop, FinalText: t.final}, err
}

type turn struct {
	r      *Runtime
	usage  runtime.Usage
	final  string
	failed bool
	look   lastLook
}

func (t *turn) run(ctx context.Context) (stop string, err error) {
	r := t.r
	for range maxSteps {
		r.injectSteers()
		if t.usage.CostKnown && r.opts.MaySpend != nil {
			if err := r.opts.MaySpend(ctx, r.cfg.BotID, t.usage.CostUSD); err != nil {
				return runtime.StopEndTurn, err
			}
		}
		r.compactWhenFull(ctx)
		ask := func() (ChatResponse, error) {
			return r.opts.Provider.Chat(ctx, ChatRequest{
				Model: r.model, System: r.system(), Messages: t.messages(), Tools: r.toolDefs(), Effort: r.effort, OneShot: r.cfg.Bare,
			}, t.show)
		}
		resp, err := ask()
		if contextTooLong(err) && r.compactAfterRejection(ctx) {
			resp, err = ask()
		}
		r.addUsage(&t.usage, resp.Usage)
		if err == nil && t.look.saysDone(resp.Message) {
			t.look.held = nil
			if t.look.open {
				return runtime.StopEndTurn, nil
			}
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
				t.add(Message{Role: "assistant", Parts: []Part{{Type: "text", Text: text + "\n\n[interrupted]"}}})
				t.final = text
			}
			return runtime.StopCancelled, nil
		}
		t.usage.ContextTokens = resp.Usage.InputTokens + resp.Usage.OutputTokens
		t.usage.ContextWindow = r.window()
		r.host.Emit(runtime.Context{Tokens: t.usage.ContextTokens, Window: r.known})
		t.add(resp.Message)
		r.noteReported(resp.Usage)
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
			continue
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

func (t *turn) messages() []Message {
	msgs := t.r.messages()
	if t.look.open {
		msgs = append(msgs, userText(lastLookPrompt))
	}
	return msgs
}

func (t *turn) add(m Message) {
	if t.look.open {
		t.look.open = false
		t.r.add(userText(lastLookPrompt))
	}
	t.r.add(m)
}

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

type lastLook struct {
	asked   bool
	open    bool
	holding bool
	held    []runtime.TextDelta
}

func (l *lastLook) saysDone(m Message) bool {
	return l.holding && len(m.ToolUses()) == 0 && strings.Contains(m.TextOf(), lastLookDone)
}

const lastLookDone = "ALL_DONE"

const lastLookPrompt = `[Check from Acorn. The user does not see this message or a reply of ` + lastLookDone + `.]

In this turn at least one command or tool call failed. Read the user's request once more.

- If every part of it is done and checked, reply with only: ` + lastLookDone + `
- If a part is not done and you have tried what can be tried, and your answer already says exactly what blocks it, reply with only: ` + lastLookDone + `
- If a way is left that you have not tried, take it now: look one level above what is missing (the folder, the index of the URL), read --help, the README or the script itself, run the step that has to come first, use another tool or source. Do not make up missing input. Then give the user the result.

An action that the user denied stays denied.`

const lastLookAnswerPrompt = `[Check from Acorn. The user does not see this message.]

You did more work after your last answer to the user, so that answer is out of date. Write the answer for the user now: what is done, and the result they asked for. The user sees this next message. Do not write ` + lastLookDone + `.`

func (r *Runtime) announce(u Part) runtime.ToolCall {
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

func (r *Runtime) runTool(ctx context.Context, u Part, ev runtime.ToolCall, truncated bool) (res toolResult, failed bool) {
	t := r.byName[u.ToolName]
	refused := ""
	switch {
	case t == nil:
		refused = "Unknown tool " + u.ToolName
	case ctx.Err() != nil:
		refused = "Cancelled by the user."
	case truncated || !json.Valid(u.Input):
		refused = "The tool input was cut off or is not valid JSON. Send the call again with complete input."
	case t.askInLoop:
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
