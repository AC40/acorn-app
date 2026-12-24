package memory

import (
	"context"
	"slices"
	"strings"
	"unicode"

	"acorn/internal/domain"
	"acorn/internal/store"
)

// People are asked for by what they are to the user ("my niece", "Jule's
// grandpa"), and a note can say it with another word, in the other language,
// or in two steps: "sister Anne, her daughter Ida".

// kin are words for the same relation.
var kin = map[string][]string{
	"mother":      {"mother", "mum", "mom", "mama", "mutter", "mutti"},
	"father":      {"father", "dad", "papa", "vater"},
	"sister":      {"sister", "schwester"},
	"brother":     {"brother", "bruder"},
	"daughter":    {"daughter", "tochter"},
	"son":         {"son", "sohn"},
	"wife":        {"wife", "ehefrau"},
	"husband":     {"husband", "ehemann"},
	"grandma":     {"grandma", "grandmother", "granny", "oma", "großmutter", "grossmutter"},
	"grandpa":     {"grandpa", "grandfather", "granddad", "opa", "großvater", "grossvater"},
	"aunt":        {"aunt", "auntie", "tante"},
	"uncle":       {"uncle", "onkel"},
	"niece":       {"niece", "nichte"},
	"nephew":      {"nephew", "neffe", "neffen"},
	"cousin":      {"cousin", "cousine", "kusine", "vetter"},
	"grandchild":  {"grandchild", "granddaughter", "grandson", "enkel", "enkelin", "enkelkind", "enkeltochter", "enkelsohn"},
	"motherinlaw": {"mother-in-law", "schwiegermutter"},
	"fatherinlaw": {"father-in-law", "schwiegervater"},
	"sisinlaw":    {"sister-in-law", "schwägerin"},
	"broinlaw":    {"brother-in-law", "schwager"},
	"partner":     {"partner", "partnerin", "lebensgefährte", "lebensgefährtin", "girlfriend", "boyfriend"},
	"neighbour":   {"neighbour", "neighbor", "nachbar", "nachbarin"},
	"landlord":    {"landlord", "landlady", "vermieter", "vermieterin"},
	"colleague":   {"colleague", "coworker", "kollege", "kollegin"},
	"boss":        {"boss", "chef", "chefin"},
}

// steps say through whom a relation goes.
var steps = map[string][]string{
	"grandma":     {"mother", "motherinlaw"},
	"grandpa":     {"father", "fatherinlaw"},
	"aunt":        {"sister", "sisinlaw"},
	"uncle":       {"brother", "broinlaw"},
	"niece":       {"sister", "brother", "daughter"},
	"nephew":      {"sister", "brother", "son"},
	"cousin":      {"aunt", "uncle"},
	"grandchild":  {"daughter", "son"},
	"motherinlaw": {"mother", "grandma"},
	"fatherinlaw": {"father", "grandpa"},
	"sisinlaw":    {"sister", "wife"},
	"broinlaw":    {"brother", "sister", "husband"},
}

// relations returns other words for the relations in a query, and the words
// of the steps they go through.
func relations(query string) (same, through []string) {
	words := strings.FieldsFunc(strings.ToLower(query), func(r rune) bool { return !unicode.IsLetter(r) && r != '-' })
	add := func(to *[]string, keys ...string) {
		for _, k := range keys {
			for _, w := range kin[k] {
				if !slices.Contains(words, w) && !slices.Contains(*to, w) {
					*to = append(*to, w)
				}
			}
		}
	}
	for k, l := range kin {
		if slices.ContainsFunc(l, func(w string) bool { return slices.Contains(words, w) }) {
			add(&same, k)
			add(&through, steps[k]...)
		}
	}
	return same, slices.DeleteFunc(through, func(w string) bool { return slices.Contains(same, w) })
}

// Search runs a full-text search for a bot (own + shared memories). Notes
// that know a relation by another word count like the word itself; those that
// know a step to it come after.
func (s *Service) Search(ctx context.Context, botID, query string, limit int) ([]domain.Memory, error) {
	f := store.MemoryFilter{BotID: botID, IncludeShared: true, Limit: limit}
	same, through := relations(query)
	f.Words = same
	list, err := s.store.SearchMemories(ctx, query, f)
	if err != nil || len(through) == 0 || len(list) >= limit {
		return list, err
	}
	f.Words, f.Limit = through, stepNotes+len(list)
	more, err := s.store.SearchMemories(ctx, "", f)
	for _, m := range more {
		if n := len(list); n < limit && !slices.ContainsFunc(list, func(o domain.Memory) bool { return o.ID == m.ID }) {
			list = append(list, m)
		}
	}
	return list, err
}

// stepNotes is how many notes a step may add.
const stepNotes = 5
