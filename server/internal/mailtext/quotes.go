package mailtext

import (
	"regexp"
	"strings"
)

var (
	wroteLine = regexp.MustCompile(`(?i)^(on .{4,200} wrote:|am .{4,200} schrieb .{1,200}:|le .{4,200} a écrit\s?:|.{0,120}<[^>]+@[^>]+> (wrote|schrieb):?)\s*$`)
	origLine  = regexp.MustCompile(`(?i)^-{2,}\s*(original message|ursprüngliche nachricht|forwarded message|weitergeleitete nachricht)\s*-{2,}\s*$`)
	headerish = regexp.MustCompile(`(?i)^(from|von):\s.+`)
)

// OwnWords is what the writer of a plain text wrote: without quoted lines,
// also when the answer stands below them. "" when nothing else is there.
func OwnWords(t string) string { return join(own(splitLines(t), true)) }

// TrimQuoted leaves out the history of a plain text: "On … wrote:" with the
// quote below it, a block of "> " lines at the end, and all that follows an
// "-----Original Message-----" or an Outlook-style "From: …" header block.
// Lines that the writer quoted without such a mark stay. A text that is
// nothing but history is kept whole.
func TrimQuoted(t string) string {
	lines := own(splitLines(t), false)
	end := len(lines)
	for end > 0 && (strings.TrimSpace(lines[end-1]) == "" || quoted(lines[end-1])) {
		end--
	}
	if out := join(lines[:end]); out != "" {
		return out
	}
	return strings.TrimSpace(strings.ReplaceAll(t, "\r\n", "\n"))
}

func splitLines(t string) []string { return strings.Split(strings.ReplaceAll(t, "\r\n", "\n"), "\n") }

func quoted(l string) bool { return strings.HasPrefix(strings.TrimSpace(l), ">") }

// own returns the lines that are not history. Lines with ">" are left out
// when dropQuotes is set, and always after an "On … wrote:".
func own(lines []string, dropQuotes bool) (out []string) {
	for i, l := range lines {
		s := strings.TrimSpace(l)
		switch {
		case quoted(l):
			if dropQuotes {
				continue
			}
		case wroteLine.MatchString(s):
			if !quoteFollows(lines[i+1:]) {
				return out // a history without marks goes on to the end
			}
			dropQuotes = true
			continue
		case origLine.MatchString(s), headerBlock(lines, i):
			return out
		}
		out = append(out, l)
	}
	return out
}

func quoteFollows(lines []string) bool {
	for _, l := range lines {
		if strings.TrimSpace(l) != "" {
			return quoted(l)
		}
	}
	return false
}

// headerBlock reports whether the header lines of an older mail start at i.
func headerBlock(lines []string, i int) bool {
	if !headerish.MatchString(strings.TrimSpace(lines[i])) || !strings.Contains(strings.Join(lines[i+1:min(i+4, len(lines))], " "), ":") {
		return false
	}
	if i == 0 {
		return true
	}
	before := strings.TrimSpace(lines[i-1])
	return before == "" || strings.HasPrefix(before, "_")
}
