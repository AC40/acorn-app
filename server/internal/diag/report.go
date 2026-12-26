package diag

import (
	"fmt"
	"strings"
)

// Section is one part of the text. docs/PRIVACY.md lists all titles.
type Section struct {
	Title string
	Lines []string
}

// maxLog bounds the log in the text, in bytes: the text goes into a feedback,
// and the relay takes 100,000 characters.
const maxLog = 60_000

// Text writes the sections, and the last lines of the log behind them.
func Text(sections []Section, logs *Logs, c *Cleaner) string {
	var b strings.Builder
	for _, s := range append(sections, Section{"Log", lastLines(logs, c)}) {
		fmt.Fprintf(&b, "%s\n", s.Title)
		for _, l := range s.Lines {
			fmt.Fprintf(&b, "  %s\n", l)
		}
		b.WriteByte('\n')
	}
	return strings.TrimRight(b.String(), "\n") + "\n"
}

func lastLines(logs *Logs, c *Cleaner) []string {
	es := logs.entries()
	lines, size, from := make([]string, len(es)), 0, len(es)
	for from > 0 {
		l := c.line(es[from-1])
		if size += len(l) + 3; size > maxLog {
			break
		}
		from--
		lines[from] = l
	}
	if from == len(es) {
		return []string{"nothing yet"}
	}
	return lines[from:]
}
