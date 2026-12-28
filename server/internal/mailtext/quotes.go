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

func OwnWords(t string) string { return join(own(splitLines(t), true)) }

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
				return out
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
