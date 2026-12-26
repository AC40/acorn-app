package native

import (
	"context"
	"errors"
	"slices"
	"strings"

	"acorn/internal/domain"
	"acorn/internal/runtime"
)

const compactPrompt = "The conversation above is getting long. Write a summary of it that lets you continue the work without the original messages: the user's goals and preferences, decisions, facts learned, files and resources touched, tool results that still matter, open tasks and next steps. Be complete but compact. Call no tools. Reply with the summary only."

// compactAt is the share of the window that a history can fill.
const compactAt = 0.75

// compactWhenFull puts a summary in place of old messages when the history
// gets too long for the window. A failure is reported to the user; the turn
// goes on with what there is.
func (r *Runtime) compactWhenFull(ctx context.Context) {
	msgs, window := r.messages(), r.workWindow()
	if estimateTokens(r.system(), r.toolDefs(), msgs) >= int(float64(window)*compactAt) {
		r.compact(ctx, msgs, window)
	}
}

// splitForCompaction returns the index where the kept tail starts: a user
// message that is not a tool result, so tool_use/tool_result pairs stay
// together. The tail holds at most keepTokens.
func splitForCompaction(msgs []Message, keepTokens int) int {
	cut := len(msgs)
	for i := len(msgs) - 1; i > 0; i-- {
		if estimateTokens("", nil, msgs[i:]) > keepTokens {
			break
		}
		if msgs[i].Role == "user" && !isToolResults(msgs[i]) {
			cut = i
		}
	}
	if cut == len(msgs) {
		// Keep at least the last real user message.
		for i := len(msgs) - 1; i > 0; i-- {
			if msgs[i].Role == "user" && !isToolResults(msgs[i]) {
				return i
			}
		}
		return len(msgs)
	}
	return cut
}

func isToolResults(m Message) bool {
	for _, p := range m.Parts {
		if p.Type == "tool_result" {
			return true
		}
	}
	return false
}

// splitInTurn cuts inside the turn that runs now, before an answer of the
// model: what was asked and the work done so far go into the summary, and
// tool calls stay with their results. 0 means there is no such place.
func splitInTurn(msgs []Message, keepTokens int) int {
	cut := 0
	for i := len(msgs) - 1; i > 0; i-- {
		if msgs[i].Role != "assistant" {
			continue
		}
		if cut > 0 && estimateTokens("", nil, msgs[i:]) > keepTokens {
			break
		}
		cut = i
	}
	return cut
}

func (r *Runtime) compact(ctx context.Context, msgs []Message, window int) {
	cut, asked := splitForCompaction(msgs, window/4), ""
	if cut >= len(msgs) || cut <= 1 || estimateTokens("", nil, msgs[cut:]) > window/4 {
		// One long turn fills the window.
		if cut = splitInTurn(msgs, window/4); cut > 0 {
			asked = lastAsked(msgs[:cut])
		}
	}
	// A head that is only the last summary gets no shorter.
	if cut < 1 || cut == 1 && (isSummary(msgs[0]) || len(msgs) < 3) || cut == 2 && isSummary(msgs[0]) {
		return
	}
	old := msgs[:cut]
	r.host.Emit(runtime.Compaction{Status: "started"})
	summary, err := r.summarizeMessages(ctx, old, compactPrompt, "")
	if err != nil {
		r.host.Emit(runtime.Compaction{Status: "failed", Error: err.Error()})
		return
	}
	full := summary
	if asked != "" {
		full += "\n\nThe user's last message, word for word:\n" + asked
	}
	r.replaceWithSummary(cut, full)
	r.host.Emit(runtime.Compaction{Status: "completed", Summary: summary})
}

const summaryTag = "<conversation_summary>"

func isSummary(m Message) bool {
	return m.Role == "user" && len(m.Parts) > 0 && strings.HasPrefix(m.Parts[0].Text, summaryTag)
}

// lastAsked is the text of the last message that the user wrote.
func lastAsked(msgs []Message) string {
	for i := len(msgs) - 1; i >= 0; i-- {
		if m := msgs[i]; m.Role == "user" && !isToolResults(m) && !isSummary(m) {
			return domain.Truncate(strings.TrimSpace(m.TextOf()), 8000)
		}
	}
	return ""
}

// replaceWithSummary puts a summary in place of the first cut messages.
func (r *Runtime) replaceWithSummary(cut int, summary string) {
	head := []Message{userText(summaryTag + "\n" + summary + "\n</conversation_summary>\n\nThis summary replaces the earlier part of our conversation.")}
	r.mu.Lock()
	defer r.mu.Unlock()
	// The history may have grown meanwhile only at the end.
	tail := withoutThinking(r.history[cut:])
	if len(tail) == 0 || tail[0].Role == "user" {
		head = append(head, Message{Role: "assistant", Parts: []Part{{Type: "text", Text: "Understood. I will continue from this summary."}}})
	}
	r.history = append(head, tail...)
}

// keepOnCompact is how much of the end of the conversation a compaction the
// user asked for keeps word for word, in tokens.
const keepOnCompact = 4000

var _ runtime.Compactor = (*Runtime)(nil)

// Compact implements runtime.Compactor. It runs between turns.
func (r *Runtime) Compact(ctx context.Context) (string, error) {
	r.mu.Lock()
	msgs := append([]Message(nil), r.history...)
	running := r.running
	r.mu.Unlock()
	if running {
		return "", errors.New("native: a turn is running")
	}
	cut := splitForCompaction(msgs, keepOnCompact)
	if cut <= 1 {
		cut = len(msgs) // one long exchange: all of it goes into the summary
	}
	if cut < 2 || estimateTokens("", nil, msgs[:cut]) < 200 {
		return "", runtime.ErrNothingToCompact
	}
	summary, err := r.summarizeMessages(ctx, msgs[:cut], compactPrompt, runtime.UseSummary)
	if err != nil {
		return "", err
	}
	r.replaceWithSummary(cut, summary)
	r.host.Emit(runtime.Context{}) // known again after the next call
	return summary, nil
}

// summarizeMessages asks the model for a summary. Its usage is emitted with
// the given source ("" inside a turn).
func (r *Runtime) summarizeMessages(ctx context.Context, msgs []Message, instructions string, source runtime.UseSource) (string, error) {
	// The summary request must end with a user message; if the history ends
	// with one, add the instructions to it.
	req := fit(msgs, int(float64(r.window())*compactAt)-estimateTokens(r.system(), r.toolDefs(), nil))
	if n := len(req); n > 0 && req[n-1].Role == "user" {
		last := req[n-1]
		last.Parts = append(append([]Part(nil), last.Parts...), Part{Type: "text", Text: "\n\n" + instructions})
		req[n-1] = last
	} else {
		req = append(req, userText(instructions))
	}
	ask := func(c ChatRequest) (string, error) {
		resp, err := r.opts.Provider.Chat(ctx, c, nil)
		if resp.Usage.InputTokens+resp.Usage.OutputTokens > 0 || resp.Usage.CostKnown {
			u := runtime.Usage{Source: source}
			r.addUsage(&u, resp.Usage)
			r.host.Emit(u)
		}
		return strings.TrimSpace(resp.Message.TextOf()), err
	}
	// The same tools and effort as in the turns: the conversation then comes
	// from the prompt cache, and its thinking stays valid.
	c := ChatRequest{Model: r.model, System: r.system(), Messages: req, Tools: r.toolDefs(), MaxTokens: 16000, Effort: r.effort}
	s, err := ask(c)
	if err == nil && s == "" && len(c.Tools) > 0 {
		// It called a tool instead of writing.
		c.Tools, c.Messages, c.OneShot = nil, withoutThinking(req), true
		s, err = ask(c)
	}
	if err != nil {
		return "", err
	}
	if s == "" {
		return "", errors.New("the model returned an empty summary")
	}
	return s, nil
}

// fit returns a copy of the messages that has room in a window: when they are
// too long, the results of tools lose most of their text, then all texts do.
// Thinking goes first: it is valid only after the messages as they were.
func fit(msgs []Message, room int) []Message {
	msgs = slices.Clone(msgs)
	if estimateTokens("", nil, msgs) > room {
		msgs = withoutThinking(msgs)
	}
	for _, cut := range []struct {
		most int
		all  bool
	}{{4000, false}, {500, false}, {4000, true}, {500, true}} {
		if estimateTokens("", nil, msgs) <= room {
			break
		}
		for i, m := range msgs {
			parts := slices.Clone(m.Parts)
			for j, p := range parts {
				if p.Type == "tool_result" || cut.all && p.Type == "text" {
					parts[j].Text, parts[j].Images = domain.Truncate(p.Text, cut.most), nil
				}
			}
			msgs[i].Parts = parts
		}
	}
	return msgs
}

// Summarize implements runtime.Runtime.
func (r *Runtime) Summarize(ctx context.Context, instructions string) (string, error) {
	msgs := r.messages()
	if len(msgs) == 0 {
		return "", errors.New("native: nothing to summarize yet")
	}
	return r.summarizeMessages(ctx, msgs, instructions, runtime.UseSummary)
}
