package engine

import (
	"strings"
	"unicode"

	"acorn/internal/routines"
)

// sentinelFilter removes the NOTHING_TO_REPORT sentinel from text that
// streams in pieces. It holds back a tail that could be the start of the
// sentinel until the next piece shows what it is.
type sentinelFilter struct {
	pending string
	seen    bool // the sentinel was in the text
}

// Write takes the next piece and returns the text that is safe to show.
func (f *sentinelFilter) Write(s string) string {
	const mark = routines.NothingToReport
	f.pending += s
	for {
		i := strings.Index(f.pending, mark)
		if i < 0 {
			break
		}
		f.seen = true
		f.pending = f.pending[:i] + f.pending[i+len(mark):]
	}
	hold := 0
	for n := min(len(mark)-1, len(f.pending)); n > 0; n-- {
		if strings.HasPrefix(mark, f.pending[len(f.pending)-n:]) {
			hold = n
			break
		}
	}
	out := f.pending[:len(f.pending)-hold]
	f.pending = f.pending[len(f.pending)-hold:]
	return out
}

// Flush returns what was held back; call it when the text ends.
func (f *sentinelFilter) Flush() string {
	out := f.pending
	f.pending = ""
	return out
}

// hasContent reports whether s says anything: a letter or a digit. What is
// left of "`NOTHING_TO_REPORT`." after filtering does not.
func hasContent(s string) bool {
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return true
		}
	}
	return false
}
