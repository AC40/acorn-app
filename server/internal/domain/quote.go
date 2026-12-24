package domain

import (
	"fmt"
	"strings"
)

// Quote is one passage a user message quotes, with the user's comment on it
// (UserMessageData.Quotes): a part of a message of the thread, or lines of a
// file.
type Quote struct {
	// ReplyRef names the quoted message and holds the text (Quote) and its
	// start on one line (Excerpt). ItemID is empty for lines of a file.
	ReplyRef
	File *QuotedFile `json:"file,omitempty"`
	// Comment is what the user says about this passage.
	Comment string `json:"comment,omitempty"`
}

// QuotedFile says which lines of a file a quote is.
type QuotedFile struct {
	Root     string `json:"root"` // shared | bot:<botId>
	Path     string `json:"path"`
	Name     string `json:"name"`
	FromLine int    `json:"fromLine"` // counted from 1
	ToLine   int    `json:"toLine"`
}

// Lines is "line 4" or "lines 4-9".
func (f QuotedFile) Lines() string {
	if f.ToLine <= f.FromLine {
		return fmt.Sprintf("line %d", f.FromLine)
	}
	return fmt.Sprintf("lines %d-%d", f.FromLine, f.ToLine)
}

// HasComment reports whether a quote carries words of the user, which make a
// message even when its text is empty.
func HasComment(quotes []Quote) bool {
	for _, q := range quotes {
		if strings.TrimSpace(q.Comment) != "" {
			return true
		}
	}
	return false
}

// QuotesLine is a short form of the quotes for transcripts.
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
