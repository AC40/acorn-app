package memory

import (
	"regexp"
	"slices"
	"strings"
	"time"

	"acorn/internal/domain"
)

type change struct {
	from, to string
	was, now string
}

type Edit struct {
	Command CommandName
	Read    string
	Takes   string
	Writes  string

	answer                 string
	written                string
	changes                []change
	added                  []int
	touchesUserWords       bool
	marked                 bool
	snippetFrom, snippetTo int
}

func newEdit(name CommandName, answer string, c change, written string) (*Edit, error) {
	if err := fits(c.to, c.was, c.now); err != nil {
		return nil, err
	}
	e := &Edit{Command: name, answer: answer, changes: []change{c}, written: written}
	before, after := strings.Split(c.was, "\n"), strings.Split(c.now, "\n")
	same := 0
	for same < min(len(before), len(after)) && before[same] == after[same] {
		same++
	}
	tail := 0
	for tail < min(len(before), len(after))-same && before[len(before)-1-tail] == after[len(after)-1-tail] {
		tail++
	}
	lost := before[same : len(before)-tail]
	e.Takes, e.touchesUserWords = strings.Join(lost, "\n"), slices.ContainsFunc(lost, isUserWords)
	var texts []string
	for i := same; i < len(after)-tail; i++ {
		e.added = append(e.added, i)
		text, _ := cutMark(after[i])
		texts = append(texts, text)
	}
	e.Writes = strings.TrimSpace(strings.Join(texts, "\n"))
	return e, nil
}

func (e *Edit) touch(content string, from, to int) {
	at := 0
	for _, line := range strings.Split(content, "\n") {
		if max(at, from) < min(at+len(line), to) && isUserWords(line) {
			e.touchesUserWords = true
			if !strings.Contains(e.Takes, line) {
				e.Takes = strings.TrimSpace(e.Takes + "\n" + line)
			}
		}
		at += len(line) + 1
	}
}

func (e *Edit) NeedsTheUser() bool {
	return e.Command == Delete || e.Command == Rename || e.touchesUserWords
}

func (e *Edit) Text() string {
	out := e.answer
	if e.snippetFrom > 0 {
		lines := strings.Split(e.changes[0].now, "\n")
		out += "\n" + numbered(lines[e.snippetFrom-1:min(len(lines), e.snippetTo)], e.snippetFrom)
	}
	if e.marked {
		out += "\nThe new lines were marked with their source, because they come from a text you read."
	}
	return out
}

func (e *Edit) MarkSource(who string, at time.Time) error {
	c := &e.changes[0]
	lines := strings.Split(c.now, "\n")
	for _, i := range e.added {
		text, mark := cutMark(lines[i])
		if strings.TrimSpace(text) == "" || mark != "" && strings.Contains(e.written, mark) {
			continue
		}
		lines[i], e.marked = strings.TrimRight(text, " \t\r")+markOf(who, at), true
	}
	c.now = strings.Join(lines, "\n")
	return fits(c.to, c.was, c.now)
}

const (
	markStart = " (says "
	nameRunes = 120
)

var (
	markEnd     = regexp.MustCompile(`, (\d{4}-\d{2}-\d{2})\)\s*$`)
	headingLine = regexp.MustCompile(`^#{1,6}([ \t]|$)`)
)

func markOf(who string, at time.Time) string {
	who = strings.Join(strings.Fields(strings.ReplaceAll(who, strings.TrimSpace(markStart), "(")), " ")
	return markStart + domain.Truncate(who, nameRunes) + ", " + at.Format(time.DateOnly) + ")"
}

func cutMark(line string) (text, mark string) {
	i := strings.LastIndex(line, markStart)
	if i < 0 || !markEnd.MatchString(line[i:]) {
		return line, ""
	}
	return line[:i], strings.TrimSpace(line[i:])
}

func isHeading(line string) bool { return headingLine.MatchString(strings.TrimSpace(line)) }

func isUserWords(line string) bool {
	_, mark := cutMark(line)
	return mark == "" && strings.TrimSpace(line) != ""
}

type Report struct {
	Text string
	Who  string
	Day  string
}

func Reports(content string) []Report {
	var out []Report
	for _, line := range strings.Split(content, "\n") {
		text, mark := cutMark(line)
		if mark == "" {
			continue
		}
		end := markEnd.FindStringSubmatchIndex(mark)
		out = append(out, Report{Text: statement(text), Who: strings.TrimPrefix(mark[:end[0]], strings.TrimSpace(markStart)+" "), Day: mark[end[2]:end[3]]})
	}
	return out
}

func SaidBy(content string) []string {
	var out []string
	for _, r := range Reports(content) {
		if !slices.Contains(out, r.Who) {
			out = append(out, r.Who)
		}
	}
	return out
}

func statement(line string) string {
	line = strings.TrimSpace(line)
	if m := bullet.FindStringSubmatch(line); m != nil {
		return m[2]
	}
	return line
}

func statements(content string) []string {
	var out []string
	for _, line := range strings.Split(content, "\n") {
		if text, _ := cutMark(line); strings.TrimSpace(text) != "" && !isHeading(line) {
			out = append(out, statement(text))
		}
	}
	return out
}
