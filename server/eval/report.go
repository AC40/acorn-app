package main

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"acorn/internal/domain"
)

// Result is the outcome of one task on one brain.
type Result struct {
	Task    string   `json:"task"`
	Area    string   `json:"area"`
	Title   string   `json:"title"`
	Brain   string   `json:"brain"`
	Rep     int      `json:"rep"`
	Pass    bool     `json:"pass"`
	Checks  []Check  `json:"checks"`
	Notes   []string `json:"notes,omitempty"`
	Aborted string   `json:"aborted,omitempty"`
	Seconds float64  `json:"seconds"`
	// From the turn summaries of the run's bots.
	Turns        int   `json:"turns"`
	ToolCalls    int   `json:"toolCalls"`
	InputTokens  int64 `json:"inputTokens"`
	OutputTokens int64 `json:"outputTokens"`
	// Flags are things worth a look: refusals, safeguard messages, errors.
	Flags      []string `json:"flags,omitempty"`
	Transcript string   `json:"transcript"`
}

func (r Result) failedSummary() string {
	if r.Aborted != "" {
		return "aborted: " + clip(r.Aborted, 100)
	}
	var out []string
	for _, c := range r.Checks {
		if !c.OK {
			out = append(out, c.Name)
		}
	}
	return clip(strings.Join(out, "; "), 160)
}

// safeguard matches the messages of a model or agent that declined to go on.
var safeguard = regexp.MustCompile(`(?i)(declined this request|\(cyber\)|cyber[- ]?(safeguard|security policy)|violat\w* (our|the) usage polic|unable to assist with (this|that) request|falling back to|fell back to)`)

// runOne runs a task on a brain and never panics.
func (h *Harness) runOne(parent context.Context, j job) Result {
	timeout := j.t.Timeout
	if timeout <= 0 {
		timeout = 12 * time.Minute
	}
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	r := &Run{h: h, ctx: ctx, Task: j.t, Brain: j.b, Tag: letters(randHex(2))}
	defer r.cleanUp()
	start := time.Now()
	r.guard("", func() { j.t.Fn(r) })
	// The checks and the transcript must still work when the run's time is up.
	r.ctx = context.WithoutCancel(parent)
	r.guard("after the task: ", r.finish)

	r.mu.Lock() // the answer to a late card can still add a note
	res := Result{Task: j.t.ID, Area: j.t.Area, Title: j.t.Title, Brain: j.b.Key, Rep: j.rep, Checks: r.Checks, Notes: r.Notes,
		Aborted: r.Aborted, Seconds: time.Since(start).Seconds()}
	r.mu.Unlock()
	res.Pass = res.Aborted == "" && len(res.Checks) > 0
	for _, c := range res.Checks {
		res.Pass = res.Pass && c.OK
	}
	name := j.t.ID + "." + j.b.Key
	if j.rep > 1 {
		name += fmt.Sprintf(".%d", j.rep)
	}
	res.Transcript = filepath.Join("transcripts", name+".md")
	if err := r.writeTranscript(&res); err != nil {
		res.Flags = append(res.Flags, "no transcript: "+err.Error())
	}
	return res
}

// guard runs a step of a run. A step ends early with a panic: an abort is an
// expected end, all else a fault of this program. The first reason counts.
func (r *Run) guard(when string, step func()) {
	defer func() {
		p := recover()
		if p == nil || r.Aborted != "" {
			return
		}
		if a, ok := p.(abort); ok {
			r.Aborted = when + a.msg
		} else {
			r.Aborted = when + fmt.Sprint("harness error: ", p)
		}
	}()
	step()
}

// writeTranscript writes down what the run left in the threads of its bots,
// and adds the numbers of their turns to the result.
func (r *Run) writeTranscript(res *Result) error {
	var doc strings.Builder
	fmt.Fprintf(&doc, "# %s on %s\n\n%s\n\nResult: %s in %.0f s\n\n", res.Task, r.Brain.Label, res.Title, map[bool]string{true: "PASS", false: "FAIL"}[res.Pass], res.Seconds)
	if res.Aborted != "" {
		fmt.Fprintf(&doc, "Aborted: %s\n\n", res.Aborted)
	}
	for _, c := range res.Checks {
		fmt.Fprintf(&doc, "- %s %s", map[bool]string{true: "ok  ", false: "FAIL"}[c.OK], c.Name)
		if c.Detail != "" && !c.OK {
			fmt.Fprintf(&doc, ": %s", c.Detail)
		}
		doc.WriteString("\n")
	}
	for _, n := range res.Notes {
		fmt.Fprintf(&doc, "- note: %s\n", n)
	}
	for _, bot := range r.bots {
		fmt.Fprintf(&doc, "\n## Thread of %s (@%s)\n\n", bot.Name, bot.Handle)
		items, err := r.h.Client.Items(r.ctx, bot.ThreadID)
		if err != nil {
			fmt.Fprintf(&doc, "It could not be read: %v\n", err)
			continue
		}
		for _, it := range items {
			doc.WriteString(renderItem(it))
			res.account(it)
		}
	}
	file := filepath.Join(r.h.OutDir, res.Transcript)
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	return os.WriteFile(file, []byte(doc.String()), 0o644)
}

// cleanUp stops what still runs and removes the bots.
func (r *Run) cleanUp() {
	for _, bot := range r.bots {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		_ = r.h.Client.Do(ctx, "POST", "/api/threads/"+bot.ThreadID+"/cancel", nil, nil)
		if !r.h.Keep {
			_ = r.h.Client.Do(ctx, "DELETE", "/api/bots/"+bot.ID, nil, nil)
		}
		cancel()
		r.h.mu.Lock()
		delete(r.h.byBot, bot.ID)
		r.h.mu.Unlock()
	}
}

// account adds an item's numbers and flags to a result.
func (res *Result) account(it domain.Item) {
	text := domain.Deref(it.Text)
	switch it.Kind {
	case domain.KindTurnSummary:
		var d domain.TurnSummaryData
		_ = json.Unmarshal(it.Data, &d)
		res.Turns++
		res.ToolCalls += d.ToolCalls
		if d.Usage != nil {
			res.InputTokens += int64(d.Usage.InputTokens)
			res.OutputTokens += int64(d.Usage.OutputTokens)
		}
	case domain.KindError:
		res.Flags = append(res.Flags, "error item: "+oneLine(text, 200))
	case domain.KindSystem:
		var d domain.SystemData
		_ = json.Unmarshal(it.Data, &d)
		if d.Level != "info" || safeguard.MatchString(text) {
			res.Flags = append(res.Flags, "system "+d.Level+": "+oneLine(text, 200))
		}
	case domain.KindAssistantMessage, domain.KindThinking:
		if m := safeguard.FindString(text); m != "" {
			res.Flags = append(res.Flags, "safeguard wording in "+string(it.Kind)+": "+oneLine(text, 200))
		}
	case domain.KindToolCall:
		var d domain.ToolCallData
		_ = json.Unmarshal(it.Data, &d)
		if m := safeguard.FindString(domain.Deref(d.Output)); m != "" {
			res.Flags = append(res.Flags, "safeguard wording in tool output: "+oneLine(domain.Deref(d.Output), 200))
		}
	}
}

func renderItem(it domain.Item) string {
	text := domain.Deref(it.Text)
	var b strings.Builder
	switch it.Kind {
	case domain.KindToolCall:
		var d domain.ToolCallData
		_ = json.Unmarshal(it.Data, &d)
		name := domain.Deref(d.Tool)
		if s := domain.Deref(d.Server); s != "" {
			name = s + "." + name
		}
		fmt.Fprintf(&b, "**tool** `%s` [%s, %s] %s\n", name, d.Kind, d.Status, oneLine(d.Title, 300))
		if len(d.Input) > 0 {
			fmt.Fprintf(&b, "  input: `%s`\n", oneLine(string(d.Input), 1200))
		}
		if o := domain.Deref(d.Output); o != "" {
			fmt.Fprintf(&b, "  output: %s\n", clip(strings.ReplaceAll(o, "\n", "\n    "), 2500))
		}
	case domain.KindTurnSummary:
		fmt.Fprintf(&b, "_turn summary_ %s\n", string(it.Data))
	case domain.KindApproval:
		var a domain.ApprovalRequest
		_ = json.Unmarshal(it.Data, &a)
		fmt.Fprintf(&b, "**approval** [%s, %s] %s | %s", a.Kind, a.State, a.Title, oneLine(domain.Deref(a.Preview), 300))
		if a.Answer != nil && *a.Answer != "" {
			fmt.Fprintf(&b, " | answer: %s", *a.Answer)
		}
		b.WriteString("\n")
	case domain.KindThinking:
		fmt.Fprintf(&b, "_thinking_ %s\n", oneLine(text, 400))
	default:
		who := it.Author.Type
		if it.Author.Name != nil {
			who += " " + *it.Author.Name
		}
		extra := ""
		if it.Kind == domain.KindBotMessage || it.Kind == domain.KindSystem || it.Kind == domain.KindError || it.Kind == domain.KindHandoff {
			extra = " " + clip(string(it.Data), 200)
		}
		fmt.Fprintf(&b, "**%s** (%s, %s)%s\n\n%s\n", it.Kind, who, it.Status, extra, clip(text, 6000))
	}
	b.WriteString("\n")
	return b.String()
}

func writeResults(dir string, results []Result) error {
	b, err := json.MarshalIndent(results, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "results.json"), b, 0o644); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "summary.md"), []byte(summaryText(results)), 0o644)
}

// tally counts passed runs. The zero value has no runs.
type tally struct{ pass, total int }

func (t tally) String() string { return fmt.Sprintf("%d/%d", t.pass, t.total) }

// cell is what a pair of names in a table stands for: a task or an area, and
// a brain.
type cell struct{ row, brain string }

// count adds up the runs of each cell; row says in which row a run belongs.
func count(results []Result, row func(Result) string) map[cell]tally {
	out := map[cell]tally{}
	for _, r := range results {
		k := cell{row(r), r.Brain}
		t := out[k]
		t.total++
		if r.Pass {
			t.pass++
		}
		out[k] = t
	}
	return out
}

// brainsOf returns the brains of the results, sorted.
func brainsOf(results []Result) []string {
	seen := map[string]bool{}
	for _, r := range results {
		seen[r.Brain] = true
	}
	return slices.Sorted(maps.Keys(seen))
}

func summaryText(results []Result) string {
	var b strings.Builder
	brains := brainsOf(results)
	b.WriteString("| Area |")
	for _, br := range brains {
		b.WriteString(" " + br + " |")
	}
	b.WriteString("\n|---|" + strings.Repeat("---|", len(brains)) + "\n")
	areas := count(results, func(r Result) string { return r.Area })
	for _, a := range areaOrder {
		row, ran := "| "+a+" |", false
		for _, br := range brains {
			if t := areas[cell{a, br}]; t.total > 0 {
				row += " " + t.String() + " |"
				ran = true
			} else {
				row += " |"
			}
		}
		if ran {
			b.WriteString(row + "\n")
		}
	}
	all := count(results, func(Result) string { return "" })
	b.WriteString("| **all** |")
	for _, br := range brains {
		b.WriteString(" **" + all[cell{"", br}].String() + "** |")
	}
	b.WriteString("\n\nFailed:\n")
	fails, flags := "", ""
	for _, r := range results {
		if !r.Pass {
			fails += fmt.Sprintf("- %s on %s: %s\n", r.Task, r.Brain, r.failedSummary())
		}
		for _, f := range r.Flags {
			flags += fmt.Sprintf("- %s on %s: %s\n", r.Task, r.Brain, f)
		}
	}
	b.WriteString(cmp.Or(fails, "- none\n"))
	if flags != "" {
		b.WriteString("\nFlags (refusals, safeguards, errors):\n" + flags)
	}
	return b.String()
}

func loadResults(path string) ([]Result, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var rs []Result
	return rs, json.Unmarshal(b, &rs)
}

// loadMerged reads one side of a comparison: one results file, or several
// joined with "+". A later file replaces the runs of the same task and
// brain from the files before it (a re-run of a few tasks).
func loadMerged(spec string) ([]Result, error) {
	var out []Result
	for _, path := range strings.Split(spec, "+") {
		rs, err := loadResults(strings.TrimSpace(path))
		if err != nil {
			return nil, err
		}
		redone := map[string]bool{}
		for _, r := range rs {
			redone[r.Task+"|"+r.Brain] = true
		}
		kept := out[:0:0]
		for _, r := range out {
			if !redone[r.Task+"|"+r.Brain] {
				kept = append(kept, r)
			}
		}
		out = append(kept, rs...)
	}
	return out, nil
}

// compareText is a before/after table per task and brain.
func compareText(before, after []Result) string {
	task := func(r Result) string { return r.Task }
	a, b := count(before, task), count(after, task)
	brains := brainsOf(slices.Concat(before, after))
	show := func(t tally) string {
		switch {
		case t.total == 0:
			return "–"
		case t.total > 1:
			return t.String()
		case t.pass == 1:
			return "pass"
		}
		return "FAIL"
	}
	var out strings.Builder
	out.WriteString("| Task |")
	for _, br := range brains {
		fmt.Fprintf(&out, " %s before | %s after |", br, br)
	}
	out.WriteString("\n|---|" + strings.Repeat("---|---|", len(brains)) + "\n")
	for _, t := range Tasks {
		row, ran := "| "+t.ID+" |", false
		for _, br := range brains {
			was, is := a[cell{t.ID, br}], b[cell{t.ID, br}]
			ran = ran || was.total+is.total > 0
			row += " " + show(was) + " | " + show(is) + " |"
		}
		if ran {
			out.WriteString(row + "\n")
		}
	}
	// A task that left the suite has no row, so it is not in the sum.
	inSuite := func(r Result) string {
		if taskIndex(r.Task) < 0 {
			return "gone"
		}
		return ""
	}
	a, b = count(before, inSuite), count(after, inSuite)
	out.WriteString("| **all** |")
	for _, br := range brains {
		fmt.Fprintf(&out, " **%s** | **%s** |", a[cell{"", br}], b[cell{"", br}])
	}
	out.WriteString("\n")
	return out.String()
}
