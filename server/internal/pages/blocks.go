package pages

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"acorn/internal/domain"
)

// Blocks of a Markdown page are fenced code blocks with the language
// "acorn" and one "key: value" per line. A view shows a collection, a
// button does something (docs/PROTOCOL.md, "Pages"):
//
//	```acorn                    ```acorn
//	view: board                 button: Refresh the numbers
//	data: deals                 routine: Daily refresh
//	group: Stage                ```
//	```

// Views are the kinds of view the apps draw.
var Views = []string{"table", "board", "list", "calendar", "chart"}

var viewKeys = []string{"view", "data", "title", "columns", "filter", "sort", "group", "date", "x", "y", "chart", "limit"}

type blockLine struct{ key, value string }

type block struct {
	line  int // of the opening fence, from 1
	lines []blockLine
	bad   []string // lines that are not "key: value"
}

func (b block) get(key string) string {
	for _, l := range b.lines {
		if l.key == key {
			return l.value
		}
	}
	return ""
}

func (b block) all(key string) []string {
	var out []string
	for _, l := range b.lines {
		if l.key == key && l.value != "" {
			out = append(out, l.value)
		}
	}
	return out
}

type lineKind int

const (
	textLine lineKind = iota
	fenceOpens
	codeLine
	fenceCloses
)

// fence follows the fenced code blocks of a Markdown text line by line.
type fence struct {
	mark string // of the open block, "" outside
	info string // what stood behind the mark
}

// next says what the next line is. A block ends only at its own mark, at
// least as long as the one that opened it, so a block can show another one.
func (f *fence) next(line string) lineKind {
	l := strings.TrimSpace(line)
	if f.mark != "" {
		if strings.HasPrefix(l, f.mark) && strings.Trim(l, f.mark[:1]) == "" {
			f.mark = ""
			return fenceCloses
		}
		return codeLine
	}
	for _, mark := range []string{"`", "~"} {
		info := strings.TrimLeft(l, mark)
		// ```code``` in one line is code inside a text.
		if n := len(l) - len(info); n >= 3 && (mark == "~" || !strings.Contains(info, mark)) {
			f.mark, f.info = l[:n], strings.TrimSpace(info)
			return fenceOpens
		}
	}
	return textLine
}

// parseBlocks finds the acorn blocks of a Markdown page.
func parseBlocks(content string) []block {
	var out []block
	var code fence
	for i, raw := range strings.Split(content, "\n") {
		kind := code.next(raw)
		if !strings.EqualFold(code.info, "acorn") {
			continue
		}
		if kind == fenceOpens {
			out = append(out, block{line: i + 1})
		}
		l := strings.TrimSpace(raw)
		if kind != codeLine || l == "" {
			continue
		}
		cur := &out[len(out)-1]
		k, v, ok := strings.Cut(l, ":")
		if !ok {
			cur.bad = append(cur.bad, l)
			continue
		}
		cur.lines = append(cur.lines, blockLine{strings.ToLower(strings.TrimSpace(k)), strings.TrimSpace(v)})
	}
	return out
}

// button is a page button as it is written on the page.
type button struct {
	name, label, kind, target string
	primary                   bool
	extra                     []string // more than one thing to do
}

// MaxButtons is how many buttons of a page work.
const MaxButtons = 30

// reActions finds the button list of an HTML page:
// <script type="application/json" id="acorn-actions">{"refresh": {"label": "Refresh", "routine": "Daily refresh"}}</script>
var reActions = regexp.MustCompile(`(?is)<script\b[^>]*\bid\s*=\s*["']?acorn-actions["']?[^>]*>(.*?)</script\s*>`)

// buttons reads the buttons of a page.
func buttons(format, content string) ([]button, error) {
	var out []button
	if format == domain.PageHTML {
		m := reActions.FindStringSubmatch(content)
		if m == nil {
			return nil, nil
		}
		var list map[string]map[string]any
		if err := json.Unmarshal([]byte(m[1]), &list); err != nil {
			return nil, invalid("the list in <script id=\"acorn-actions\"> is not valid JSON: %v", err)
		}
		for _, name := range sortedKeys(list) {
			b := button{name: name, label: name}
			for _, k := range sortedKeys(list[name]) {
				v, _ := list[name][k].(string)
				switch k {
				case "label":
					b.label = v
				case "style":
					b.primary = v == "primary"
				default:
					b.set(k, v)
				}
			}
			out = append(out, b)
		}
	} else {
		for _, bl := range parseBlocks(content) {
			for _, l := range bl.lines {
				switch {
				case l.key == "button":
					out = append(out, button{label: l.value})
				case len(out) == 0 || bl.get("button") == "":
				case l.key == "style":
					out[len(out)-1].primary = l.value == "primary"
				default:
					out[len(out)-1].set(l.key, l.value)
				}
			}
		}
	}
	for i := range out {
		out[i].label = domain.Truncate(strings.Join(strings.Fields(out[i].label), " "), 60)
	}
	return out[:min(len(out), MaxButtons)], nil
}

func (b *button) set(kind, target string) {
	if b.kind != "" {
		b.extra = append(b.extra, kind)
		return
	}
	b.kind, b.target = kind, strings.TrimSpace(target)
}

// CheckBlocks lists what is wrong with the blocks of a page, for the bot
// that wrote it: unknown words, data or columns that do not exist, buttons
// that cannot run.
func (s *Service) CheckBlocks(ctx context.Context, p domain.Page) []string {
	var out []string
	say := func(format string, a ...any) {
		if len(out) < 10 {
			out = append(out, fmt.Sprintf(format, a...))
		}
	}
	if p.Format == domain.PageMarkdown {
		for _, b := range parseBlocks(domain.Deref(p.Content)) {
			s.checkBlock(ctx, p, b, func(format string, a ...any) {
				say("block at line %d: "+format, append([]any{b.line}, a...)...)
			})
		}
	}
	acts, err := s.Actions(ctx, p)
	if err != nil {
		say("%v", err)
	}
	for _, a := range acts {
		if a.Problem != "" {
			say("button %q: %s", a.Label, a.Problem)
		}
	}
	return out
}

func (s *Service) checkBlock(ctx context.Context, p domain.Page, b block, say func(string, ...any)) {
	for _, l := range b.bad {
		say("the line %q is not \"key: value\"", domain.Truncate(l, 40))
	}
	view := strings.ToLower(b.get("view"))
	if b.get("button") != "" {
		if view != "" {
			say("a block is a view or buttons, not both")
		}
		return
	}
	if !slices.Contains(Views, view) {
		say("give view: %s, or button: <label>", strings.Join(Views, " | "))
		return
	}
	for _, l := range b.lines {
		if !slices.Contains(viewKeys, l.key) {
			say("unknown key %q (known: %s)", l.key, strings.Join(viewKeys, ", "))
		}
	}
	c, err := s.FindCollection(ctx, p.ID, b.get("data"))
	if err != nil {
		say("%v. data_create makes it", err)
		return
	}
	col := func(key string, types ...string) {
		ref := b.get(key)
		if ref == "" || key == "y" && strings.EqualFold(ref, "count") {
			return
		}
		got, err := FindColumn(c.Columns, ref)
		if err != nil {
			say("%s: %v", key, err)
		} else if len(types) > 0 && !slices.Contains(types, got.Type) {
			say("%s: %q is a %s column; it needs %s", key, got.Name, got.Type, strings.Join(types, " or "))
		}
	}
	for _, n := range strings.Split(b.get("columns"), ",") {
		if n = strings.TrimSpace(n); n != "" {
			if _, err := FindColumn(c.Columns, n); err != nil {
				say("columns: %v", err)
			}
		}
	}
	for _, f := range b.all("filter") {
		if _, err := parseCondition(c.Columns, f, time.Now()); err != nil {
			say("filter: %v", err)
		}
	}
	if _, err := parseSort(c.Columns, b.get("sort")); err != nil {
		say("sort: %v", err)
	}
	hasType := func(t string) bool {
		return slices.ContainsFunc(liveColumns(c.Columns), func(c domain.Column) bool { return c.Type == t })
	}
	switch view {
	case "board":
		col("group", domain.ColChoice, domain.ColPerson, domain.ColCheckbox)
		if b.get("group") == "" && !hasType(domain.ColChoice) {
			say("a board needs group: <a choice column>")
		}
	case "calendar":
		col("date", domain.ColDate)
		if b.get("date") == "" && !hasType(domain.ColDate) {
			say("a calendar needs date: <a date column>")
		}
	case "chart":
		col("x")
		col("y", domain.ColNumber)
		if k := b.get("chart"); k != "" && !slices.Contains([]string{"bar", "line", "pie"}, k) {
			say("chart: is bar, line or pie")
		}
		if b.get("x") == "" {
			say("a chart needs x: <column>")
		}
	default:
		col("group")
	}
}
