package memory

import (
	"cmp"
	"slices"
	"strings"
	"time"
	"unicode"

	"acorn/internal/domain"
)

// A memory holds what is true now. What it said before stays with it, with
// the day until which it did, the newest first.

const (
	pastValues = 4
	pastRunes  = 300
	// A change so soon after is a slip put right, not a new state of things.
	pastSlip = 10 * time.Minute
)

// outlived adds what m says now to its past, before next takes its place.
func outlived(m domain.Memory, next string, now time.Time) domain.Past {
	old := strings.Join(strings.Fields(m.Content), " ")
	if now.Sub(m.UpdatedAt) < pastSlip || strings.Contains(old, Gone) || !loses(old, next) {
		return m.Past
	}
	return addPast(m.Past, m, now)
}

func addPast(past domain.Past, m domain.Memory, until time.Time) domain.Past {
	v := domain.PastValue{Until: until.Format("2 Jan 2006"), Text: domain.Truncate(strings.Join(strings.Fields(m.Content), " "), pastRunes)}
	if m.Source == domain.SourceOutside {
		v.SaidBy = cmp.Or(m.SaidBy, "somebody")
	}
	return joinPast(domain.Past{v}, past)
}

func joinPast(parts ...domain.Past) (out domain.Past) {
	for _, v := range slices.Concat(parts...) {
		if !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out[:min(len(out), pastValues)]
}

// loses says whether a word or a number of old is not in next.
func loses(old, next string) bool {
	split := func(s string) []string {
		return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	}
	have := split(next)
	return slices.ContainsFunc(split(old), func(w string) bool { return !slices.Contains(have, w) })
}

// PastSaidBy names the other people whose words are in the past of a list.
// Who reads that has read text of others, whoever wrote what is true now.
func PastSaidBy(list []domain.Memory) []string {
	var out []string
	for _, m := range list {
		for _, v := range m.Past {
			if v.SaidBy != "" && !slices.Contains(out, v.SaidBy) {
				out = append(out, v.SaidBy)
			}
		}
	}
	return out
}
