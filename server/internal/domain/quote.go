package domain

import (
	"fmt"
	"strings"
)

type Quote struct {
	ReplyRef
	File    *QuotedFile `json:"file,omitempty"`
	Comment string      `json:"comment,omitempty"`
}

type QuotedFile struct {
	Root     string `json:"root"`
	Path     string `json:"path"`
	Name     string `json:"name"`
	FromLine int    `json:"fromLine"`
	ToLine   int    `json:"toLine"`
}

func (f QuotedFile) Lines() string {
	if f.ToLine <= f.FromLine {
		return fmt.Sprintf("line %d", f.FromLine)
	}
	return fmt.Sprintf("lines %d-%d", f.FromLine, f.ToLine)
}

func HasComment(quotes []Quote) bool {
	for _, q := range quotes {
		if strings.TrimSpace(q.Comment) != "" {
			return true
		}
	}
	return false
}

func QuotesLine(quotes []Quote) string {
	var parts []string
	for _, q := range quotes {
		from := fmt.Sprintf("#%d", q.Seq)
		if q.File != nil {
			from = q.File.Name + ", " + q.File.Lines()
		}
		line := fmt.Sprintf("(quotes %s: %q)", from, q.Excerpt)
		if c := strings.TrimSpace(q.Comment); c != "" {
			line += " " + c
		}
		parts = append(parts, line)
	}
	return strings.Join(parts, "\n")
}
