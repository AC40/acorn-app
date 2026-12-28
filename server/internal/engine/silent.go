package engine

import (
	"strings"
	"unicode"

	"acorn/internal/routines"
)

type sentinelFilter struct {
	pending string
	seen    bool
}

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

func (f *sentinelFilter) Flush() string {
	out := f.pending
	f.pending = ""
	return out
}

func hasContent(s string) bool {
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return true
		}
	}
	return false
}
