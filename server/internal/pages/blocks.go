package pages

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"acorn/internal/domain"
)

type blockLine struct{ key, value string }

type block struct {
	line  int
	lines []blockLine
	bad   []string
}

func (b block) get(key string) string {
	for _, l := range b.lines {
		if l.key == key {
			return l.value
		}
	}
	return ""
}

type lineKind int

const (
	textLine lineKind = iota
	fenceOpens
	codeLine
	fenceCloses
)

type fence struct {
	mark string
	info string
}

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
		if n := len(l) - len(info); n >= 3 && (mark == "~" || !strings.Contains(info, mark)) {
			f.mark, f.info = l[:n], strings.TrimSpace(info)
			return fenceOpens
		}
	}
	return textLine
}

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

type button struct {
	name, label, kind, target string
	primary                   bool
	extra                     []string
}

const MaxButtons = 30

var reActions = regexp.MustCompile(`(?is)<script\b[^>]*\bid\s*=\s*["']?acorn-actions["']?[^>]*>(.*?)</script\s*>`)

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

func (s *Service) CheckBlocks(ctx context.Context, p domain.Page) []string {
	var out []string
	say := func(format string, a ...any) {
		if len(out) < 10 {
			out = append(out, fmt.Sprintf(format, a...))
		}
	}
	if p.Format == domain.PageMarkdown {
		for _, b := range parseBlocks(domain.Deref(p.Content)) {
			b.check(func(format string, a ...any) {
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

func (b block) check(say func(string, ...any)) {
	for _, l := range b.bad {
		say("the line %q is not \"key: value\"", domain.Truncate(l, 40))
	}
	if b.get("button") == "" {
		say("give button: <label> and what it does")
	}
}

func sortedKeys[V any](m map[string]V) []string { return slices.Sorted(maps.Keys(m)) }
