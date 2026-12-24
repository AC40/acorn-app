package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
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
func (h *Harness) runOne(parent context.Context, t *Task, b BrainSpec, rep int) (res Result) {
	timeout := t.Timeout
	if timeout <= 0 {
		timeout = 12 * time.Minute
	}
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	r := &Run{h: h, ctx: ctx, Task: t, Brain: b, Tag: letters(randHex(2))}
	start := time.Now()
	func() {
		defer func() {
			if p := recover(); p != nil {
				if a, ok := p.(abort); ok {
					r.Aborted = a.msg
					return
				}
				r.Aborted = fmt.Sprint("harness error: ", p)
			}
		}()
		t.Fn(r)
	}()
	// The checks and the transcript must still work when the run's time is up.
	r.ctx = context.WithoutCancel(parent)
	func() {
		defer func() {
			if p := recover(); p != nil && r.Aborted == "" {
				r.Aborted = fmt.Sprint("after the task: ", p)
			}
		}()
		r.finish()
	}()

	res = Result{Task: t.ID, Area: t.Area, Title: t.Title, Brain: b.Key, Rep: rep, Checks: r.Checks, Notes: r.Notes,
		Aborted: r.Aborted, Seconds: time.Since(start).Seconds()}
	res.Pass = r.Aborted == "" && len(r.Checks) > 0
	for _, c := range r.Checks {
		res.Pass = res.Pass && c.OK
	}

	name := fmt.Sprintf("%s.%s", t.ID, b.Key)
	if rep > 1 {
		name += fmt.Sprintf(".%d", rep)
	}
	res.Transcript = filepath.Join("transcripts", name+".md")
	var doc strings.Builder
	fmt.Fprintf(&doc, "# %s on %s\n\n%s\n\nResult: %s in %.0f s\n\n", t.ID, b.Label, t.Title, map[bool]string{true: "PASS", false: "FAIL"}[res.Pass], res.Seconds)
	if r.Aborted != "" {
		fmt.Fprintf(&doc, "Aborted: %s\n\n", r.Aborted)
	}
	for _, c := range r.Checks {
		fmt.Fprintf(&doc, "- %s %s", map[bool]string{true: "ok  ", false: "FAIL"}[c.OK], c.Name)
		if c.Detail != "" && !c.OK {
			fmt.Fprintf(&doc, ": %s", c.Detail)
		}
		doc.WriteString("\n")
	}
	for _, n := range r.Notes {
		fmt.Fprintf(&doc, "- note: %s\n", n)
	}
	for _, bot := range r.bots {
		items, err := h.Client.Items(r.ctx, bot.ThreadID)
		if err != nil {
			continue
		}
		fmt.Fprintf(&doc, "\n## Thread of %s (@%s)\n\n", bot.Name, bot.Handle)
		for _, it := range items {
			doc.WriteString(renderItem(it))
			h.account(&res, it)
		}
	}
	_ = os.MkdirAll(filepath.Join(h.OutDir, "transcripts"), 0o755)
	_ = os.WriteFile(filepath.Join(h.OutDir, res.Transcript), []byte(doc.String()), 0o644)

	// Clean up: stop what still runs, then remove the bots.
	for _, bot := range r.bots {
		c, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		_ = h.Client.Do(c, "POST", "/api/threads/"+bot.ThreadID+"/cancel", nil, nil)
		if !h.Keep {
			_ = h.Client.Do(c, "DELETE", "/api/bots/"+bot.ID, nil, nil)
		}
		cancel()
		h.mu.Lock()
		delete(h.byBot, bot.ID)
		h.mu.Unlock()
	}
	return res
}

// account adds an item's numbers and flags to a result.
func (h *Harness) account(res *Result, it domain.Item) {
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
		res.Flags = append(res.Flags, "error item: "+clip(oneLine(text), 200))
	case domain.KindSystem:
		var d domain.SystemData
		_ = json.Unmarshal(it.Data, &d)
		if d.Level != "info" || safeguard.MatchString(text) {
			res.Flags = append(res.Flags, "system "+d.Level+": "+clip(oneLine(text), 200))
		}
	case domain.KindAssistantMessage, domain.KindThinking:
		if m := safeguard.FindString(text); m != "" {
			res.Flags = append(res.Flags, "safeguard wording in "+it.Kind+": "+clip(oneLine(text), 200))
		}
	case domain.KindToolCall:
		var d domain.ToolCallData
		_ = json.Unmarshal(it.Data, &d)
		if m := safeguard.FindString(domain.Deref(d.Output)); m != "" {
			res.Flags = append(res.Flags, "safeguard wording in tool output: "+clip(oneLine(domain.Deref(d.Output)), 200))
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
		fmt.Fprintf(&b, "**tool** `%s` [%s, %s] %s\n", name, d.Kind, d.Status, clip(oneLine(d.Title), 300))
		if len(d.Input) > 0 {
			fmt.Fprintf(&b, "  input: `%s`\n", clip(oneLine(string(d.Input)), 1200))
		}
		if o := domain.Deref(d.Output); o != "" {
			fmt.Fprintf(&b, "  output: %s\n", clip(strings.ReplaceAll(o, "\n", "\n    "), 2500))
		}
	case domain.KindTurnSummary:
		fmt.Fprintf(&b, "_turn summary_ %s\n", string(it.Data))
	case domain.KindApproval:
		var a domain.ApprovalRequest
		_ = json.Unmarshal(it.Data, &a)
		fmt.Fprintf(&b, "**approval** [%s, %s] %s | %s", a.Kind, a.State, a.Title, clip(oneLine(domain.Deref(a.Preview)), 300))
		if a.Answer != nil && *a.Answer != "" {
			fmt.Fprintf(&b, " | answer: %s", *a.Answer)
		}
		b.WriteString("\n")
	case domain.KindThinking:
		fmt.Fprintf(&b, "_thinking_ %s\n", clip(oneLine(text), 400))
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

func writeResults(h *Harness, results []Result) error {
	b, err := json.MarshalIndent(results, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(h.OutDir, "results.json"), b, 0o644); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(h.OutDir, "summary.md"), []byte(summaryText(h, results)), 0o644)
}

type tally struct{ pass, total int }

func (t tally) String() string { return fmt.Sprintf("%d/%d", t.pass, t.total) }

func summaryText(h *Harness, results []Result) string {
	var b strings.Builder
	brains := []string{}
	seen := map[string]bool{}
	for _, r := range results {
		if !seen[r.Brain] {
			seen[r.Brain] = true
			brains = append(brains, r.Brain)
		}
	}
	total := map[string]*tally{}
	area := map[string]map[string]*tally{}
	for _, r := range results {
		if total[r.Brain] == nil {
			total[r.Brain] = &tally{}
			area[r.Brain] = map[string]*tally{}
		}
		if area[r.Brain][r.Area] == nil {
			area[r.Brain][r.Area] = &tally{}
		}
		total[r.Brain].total++
		area[r.Brain][r.Area].total++
		if r.Pass {
			total[r.Brain].pass++
			area[r.Brain][r.Area].pass++
		}
	}
	b.WriteString("| Area |")
	for _, br := range brains {
		b.WriteString(" " + br + " |")
	}
	b.WriteString("\n|---|" + strings.Repeat("---|", len(brains)) + "\n")
	for _, a := range areaOrder {
		row := "| " + a + " |"
		any := false
		for _, br := range brains {
			if t := area[br][a]; t != nil {
				row += " " + t.String() + " |"
				any = true
			} else {
				row += " |"
			}
		}
		if any {
			b.WriteString(row + "\n")
		}
	}
	b.WriteString("| **all** |")
	for _, br := range brains {
		b.WriteString(" **" + total[br].String() + "** |")
	}
	b.WriteString("\n\nFailed:\n")
	fails := 0
	for _, r := range results {
		if !r.Pass {
			fails++
			fmt.Fprintf(&b, "- %s on %s: %s\n", r.Task, r.Brain, r.failedSummary())
		}
	}
	if fails == 0 {
		b.WriteString("- none\n")
	}
	flags := 0
	for _, r := range results {
		for _, f := range r.Flags {
			if flags == 0 {
				b.WriteString("\nFlags (refusals, safeguards, errors):\n")
			}
			flags++
			fmt.Fprintf(&b, "- %s on %s: %s\n", r.Task, r.Brain, f)
		}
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

// printCompare prints a before/after table per task and brain.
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

func printCompare(before, after string) error {
	a, err := loadMerged(before)
	if err != nil {
		return err
	}
	b, err := loadMerged(after)
	if err != nil {
		return err
	}
	type cell struct{ pass, total int }
	index := func(rs []Result) (map[string]*cell, []string) {
		m := map[string]*cell{}
		brains := map[string]bool{}
		for _, r := range rs {
			k := r.Task + "|" + r.Brain
			if m[k] == nil {
				m[k] = &cell{}
			}
			m[k].total++
			if r.Pass {
				m[k].pass++
			}
			brains[r.Brain] = true
		}
		return m, sortedKeys(brains)
	}
	ma, ba := index(a)
	mb, bb := index(b)
	brains := ba
	if len(bb) > len(ba) {
		brains = bb
	}
	show := func(c *cell) string {
		if c == nil {
			return "–"
		}
		if c.total == 1 {
			return map[bool]string{true: "pass", false: "FAIL"}[c.pass == 1]
		}
		return fmt.Sprintf("%d/%d", c.pass, c.total)
	}
	fmt.Print("| Task |")
	for _, br := range brains {
		fmt.Printf(" %s before | %s after |", br, br)
	}
	fmt.Print("\n|---|" + strings.Repeat("---|---|", len(brains)) + "\n")
	sum := map[string]*[4]int{}
	for _, t := range Tasks {
		row := "| " + t.ID + " |"
		any := false
		for _, br := range brains {
			ca, cb := ma[t.ID+"|"+br], mb[t.ID+"|"+br]
			any = any || ca != nil || cb != nil
			row += " " + show(ca) + " | " + show(cb) + " |"
			if sum[br] == nil {
				sum[br] = &[4]int{}
			}
			if ca != nil {
				sum[br][0] += ca.pass
				sum[br][1] += ca.total
			}
			if cb != nil {
				sum[br][2] += cb.pass
				sum[br][3] += cb.total
			}
		}
		if any {
			fmt.Println(row)
		}
	}
	fmt.Print("| **all** |")
	for _, br := range brains {
		s := sum[br]
		fmt.Printf(" **%d/%d** | **%d/%d** |", s[0], s[1], s[2], s[3])
	}
	fmt.Println()
	return nil
}
