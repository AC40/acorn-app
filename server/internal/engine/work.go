package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"acorn/internal/domain"
	"acorn/internal/runtime"
)

// Work that goes on after a turn that failed or was cut off. The new turn
// gets the same input, and with it a list of what already ran, so that the
// brain goes on instead of doing it all again.

// Who made a turn go on.
const (
	byUser     = "user"
	byAuto     = "auto"     // the limit started again
	byRestart  = "restart"  // the server came back
	byFallback = "fallback" // another brain took over in the same turn
)

// continuation marks an input that takes up work of earlier turns.
type continuation struct {
	Turns []string `json:"turns"`
	Why   string   `json:"why"` // for the brain: "the server restarted"
	By    string   `json:"by"`
	// Item is the error item this work comes from ("" = none).
	Item string `json:"item,omitempty"`
	// Auto: the user (or the setting) wants it to go on by itself when a
	// limit starts again.
	Auto bool `json:"auto,omitempty"`
	// claim is the setting that stands for this continuation. Whoever
	// deletes it runs it, so it runs once.
	claim string
}

// workDone is what the turns of some work did.
type workDone struct {
	ran     []string // titles of actions with an effect
	unclear []string // ran when the turn ended
	lines   []string // every action, for the brain
	notRun  []string // waited for the user's approval
	wrote   []string // what the user wrote into the running turn
	any     bool     // the turns left something in the thread
	unread  bool     // a turn could not be read: there may be more than this says
}

const (
	maxWorkLines  = 40
	workOutput    = 300
	maxWorkTitles = 5
)

// workOf reads what turns did. The items may be those of a turn that a
// server stop cut off.
func (e *Engine) workOf(ctx context.Context, threadID string, turns []string) workDone {
	var w workDone
	for _, turn := range turns {
		items, err := e.Store.TurnItems(ctx, threadID, turn)
		if err != nil {
			e.Log.Error("engine: what a turn did", "turn", turn, "err", err)
			w.unread, w.any = true, true
			continue
		}
		waited := notAllowed(items)
		for _, it := range items {
			switch it.Kind {
			case domain.KindUserMessage:
				var d domain.UserMessageData
				_ = json.Unmarshal(it.Data, &d)
				if d.Steered {
					w.wrote = append(w.wrote, domain.Truncate(domain.Deref(it.Text), 2000))
				}
			case domain.KindAssistantMessage, domain.KindThinking, domain.KindPlan:
				w.any = true
			case domain.KindToolCall:
				w.any = true
				var d domain.ToolCallData
				_ = json.Unmarshal(it.Data, &d)
				w.add(it, d, waited[it.ID])
			}
		}
	}
	return w
}

// notAllowed are the ids of the tool calls in a turn that waited for a yes
// that did not come. A card names its action by the title only. It stands
// below the step it asks about, so it belongs to the nearest one above that
// has no card yet; a step that was asked about twice has two.
func notAllowed(items []domain.Item) map[string]bool {
	no := map[string]bool{}
	steps := map[string][]string{} // by title
	for _, it := range items {
		switch it.Kind {
		case domain.KindToolCall:
			var d domain.ToolCallData
			_ = json.Unmarshal(it.Data, &d)
			steps[d.Title] = append(steps[d.Title], it.ID)
		case domain.KindApproval:
			var r domain.ApprovalRequest
			_ = json.Unmarshal(it.Data, &r)
			l := steps[r.Title]
			if len(l) == 0 {
				continue
			}
			step := l[len(l)-1]
			for _, id := range slices.Backward(l) {
				if _, asked := no[id]; !asked {
					step = id
					break
				}
			}
			no[step] = r.State != domain.ApprovalAllowed
		}
	}
	return no
}

func (w *workDone) add(it domain.Item, d domain.ToolCallData, waited bool) {
	title := domain.Truncate(oneLine(d.Title), 160)
	ended := d.Status == "completed" || d.Status == "failed" && it.Status != domain.ItemCancelled
	if waited && d.Status != "completed" {
		w.notRun = append(w.notRun, title)
		return
	}
	effect := hasEffect(d)
	if !ended {
		if effect {
			w.unclear = append(w.unclear, title)
		}
		return
	}
	if effect {
		w.ran = append(w.ran, title)
	}
	line := title + ": " + d.Status
	if out := strings.TrimSpace(domain.Deref(d.Output)); out != "" {
		line += ". Output: " + domain.Truncate(oneLine(out), workOutput)
	}
	w.lines = append(w.lines, line)
}

// titles are the last few names for the card.
func titles(all []string) []string {
	if len(all) > maxWorkTitles {
		all = all[len(all)-maxWorkTitles:]
	}
	return slices.Clone(all)
}

var (
	readWords  = []string{"get", "list", "search", "read", "fetch", "find", "query", "describe", "view", "show", "status", "devices", "screenshot", "path", "look", "lookup", "count", "check"}
	writeWords = []string{"create", "update", "delete", "send", "write", "post", "set", "add", "remove", "run", "start", "move", "edit", "insert", "reply", "message", "save", "stop", "cancel", "react", "attach", "click", "type", "key"}
)

// hasEffect says whether an action may have changed something. When it is
// not clear, it counts as one that did.
func hasEffect(d domain.ToolCallData) bool {
	switch d.Kind {
	case "read", "search", "think", "fetch":
		return false
	}
	tool := domain.Deref(d.Tool)
	if tool == "" {
		return d.Kind != "other" || !startsWithRead(d.Title)
	}
	words := splitWords(tool)
	has := func(set []string) bool {
		return slices.ContainsFunc(words, func(w string) bool { return slices.Contains(set, w) })
	}
	return has(writeWords) || !has(readWords)
}

func startsWithRead(title string) bool {
	w := splitWords(title)
	return len(w) > 0 && slices.Contains(readWords, w[0])
}

// splitWords takes a tool name apart: search_history, listIssues, …
func splitWords(s string) []string {
	var b strings.Builder
	prevLower := false
	for _, r := range s {
		switch {
		case !unicode.IsLetter(r) && !unicode.IsDigit(r):
			b.WriteByte(' ')
			prevLower = false
			continue
		case unicode.IsUpper(r) && prevLower:
			b.WriteByte(' ')
		}
		prevLower = unicode.IsLower(r) || unicode.IsDigit(r)
		b.WriteRune(unicode.ToLower(r))
	}
	return strings.Fields(b.String())
}

// addContinuation puts in front of an input what the turns before it did.
func (e *Engine) addContinuation(ctx context.Context, bot domain.Bot, in *input, blocks []runtime.ContentBlock) []runtime.ContentBlock {
	c := in.again
	if c == nil || len(blocks) == 0 || isSlashCommand(bot, in) {
		return blocks
	}
	out := slices.Clone(blocks)
	out[0].Text = continuationText(c, e.workOf(ctx, bot.ThreadID, c.Turns)) + out[0].Text
	return out
}

func continuationText(c *continuation, w workDone) string {
	var b strings.Builder
	fmt.Fprintf(&b, "[Notice from Acorn: you already worked on the message below, but the work stopped before it was finished (%s). Go on where it stopped; do not start again from the beginning.\n", c.Why)
	if w.unread {
		b.WriteString("Acorn could not read all of what you did, so it is not known what already ran. Check that first, before you do anything that must not happen twice (a message, a payment, a post). When you cannot check it, ask the user.\n")
	}
	if n := len(w.lines); n > 0 {
		b.WriteString("These actions already ran. Do not do them again:\n")
		if n > maxWorkLines {
			fmt.Fprintf(&b, "- (%d earlier actions are left out)\n", n-maxWorkLines)
		}
		for _, l := range w.lines[max(0, n-maxWorkLines):] {
			b.WriteString("- " + l + "\n")
		}
	} else if len(w.unclear) == 0 && !w.unread {
		b.WriteString("No action had run yet.\n")
	}
	if len(w.unclear) > 0 {
		b.WriteString("These actions were running when the work stopped, so it is not known whether they took effect. Check that first, before you do one of them again. When you cannot check it and doing it twice would do harm (a message, a payment, a post), ask the user:\n")
		for _, l := range w.unclear {
			b.WriteString("- " + l + "\n")
		}
	}
	if len(w.notRun) > 0 {
		b.WriteString("These actions waited for the user's approval and did not run:\n")
		for _, l := range w.notRun {
			b.WriteString("- " + l + "\n")
		}
	}
	for _, l := range w.wrote {
		fmt.Fprintf(&b, "While you worked, the user also wrote: %q\n", l)
	}
	b.WriteString("If the chat shows that the message was dealt with since then, say so in one sentence and do nothing else.]\n\n")
	return b.String()
}
