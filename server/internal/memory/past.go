package memory

import (
	"cmp"
	"slices"
	"strings"
	"time"
	"unicode"

	"acorn/internal/domain"
)

const (
	pastValues = 4
	pastRunes  = 300
	pastSlip   = 10 * time.Minute
)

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

func loses(old, next string) bool {
	split := func(s string) []string {
		return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	}
	have := split(next)
	return slices.ContainsFunc(split(old), func(w string) bool { return !slices.Contains(have, w) })
}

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
