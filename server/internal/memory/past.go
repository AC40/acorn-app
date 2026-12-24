package memory

import (
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"acorn/internal/domain"
)

// A memory holds what is true now. What it said before stays with it, with
// the day until which it did: "until 3 Mar 2027: …", the newest first.

const (
	pastLines = 4
	pastRunes = 300
	// A change so soon after is a slip put right, not a new state of things.
	pastSlip = 10 * time.Minute
)

// outlived adds what m says now to its past, before next takes its place.
func outlived(m domain.Memory, next string, now time.Time) string {
	old := strings.Join(strings.Fields(m.Content), " ")
	if now.Sub(m.UpdatedAt) < pastSlip || strings.Contains(old, Gone) || !loses(old, next) {
		return m.Past
	}
	return addPast(m.Past, m, now)
}

func addPast(past string, m domain.Memory, until time.Time) string {
	l := "until " + until.Format("2 Jan 2006")
	if m.Source == domain.SourceOutside {
		l += " (says " + m.SaidBy + ")"
	}
	l += ": " + domain.Truncate(strings.Join(strings.Fields(m.Content), " "), pastRunes)
	return joinPast(l, past)
}

func joinPast(parts ...string) string {
	var lines []string
	for _, p := range parts {
		for _, l := range strings.Split(p, "\n") {
			if l != "" && !slices.Contains(lines, l) {
				lines = append(lines, l)
			}
		}
	}
	return strings.Join(lines[:min(len(lines), pastLines)], "\n")
}

// loses says whether a word or a number of old is not in next.
func loses(old, next string) bool {
	split := func(s string) []string {
		return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	}
	have := split(next)
	return slices.ContainsFunc(split(old), func(w string) bool { return !slices.Contains(have, w) })
}

var pastSaid = regexp.MustCompile(`(?m)^until [^:(\n]* \(says (.*?)\): `)

// PastSaidBy names the other people whose words are in the past of a list.
// Who reads that has read text of others, whoever wrote what is true now.
func PastSaidBy(list []domain.Memory) []string {
	var out []string
	for _, m := range list {
		for _, x := range pastSaid.FindAllStringSubmatch(m.Past, -1) {
			if !slices.Contains(out, x[1]) {
				out = append(out, x[1])
			}
		}
	}
	return out
}
