package voice

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"acorn/internal/domain"
	"acorn/internal/httpx"
	"acorn/internal/store"
)

type Term struct {
	ID    string   `json:"id"`
	Term  string   `json:"term"`
	Say   string   `json:"say"`
	Heard []string `json:"heard"`
}

type TermInput struct {
	Term  *string   `json:"term"`
	Say   *string   `json:"say"`
	Heard *[]string `json:"heard"`
}

const (
	termsKey    = "voice_terms"
	maxTerms    = 200
	maxKeyterms = 50
	maxKeyterm  = 20
)

type Glossary struct {
	store  *store.Store
	editMu sync.Mutex
}

func NewGlossary(st *store.Store) *Glossary { return &Glossary{store: st} }

func (s *Glossary) Terms(ctx context.Context) ([]Term, error) {
	raw, err := s.store.Setting(ctx, termsKey)
	out := []Term{}
	if err != nil || raw == "" {
		return out, err
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil, fmt.Errorf("read the names and terms: %w", err)
	}
	for i := range out {
		out[i].Heard = domain.NonNil(out[i].Heard)
	}
	return out, nil
}

func (s *Glossary) saveTerms(ctx context.Context, list []Term) error {
	sort.SliceStable(list, func(i, j int) bool { return strings.ToLower(list[i].Term) < strings.ToLower(list[j].Term) })
	return s.store.SetSetting(ctx, termsKey, string(domain.MustJSON(list)))
}

func (s *Glossary) SaveTerm(ctx context.Context, id string, in TermInput) (Term, error) {
	s.editMu.Lock()
	defer s.editMu.Unlock()
	list, err := s.Terms(ctx)
	if err != nil {
		return Term{}, err
	}
	at := -1
	t := Term{ID: domain.NewID(), Heard: []string{}}
	if id != "" {
		for i := range list {
			if list[i].ID == id {
				at, t = i, list[i]
			}
		}
		if at < 0 {
			return t, httpx.Err(404, "not_found", "That term is not in the list any more.", "")
		}
	}
	if in.Term != nil {
		t.Term = clean(*in.Term)
	}
	if in.Say != nil {
		t.Say = clean(*in.Say)
	}
	if in.Heard != nil {
		t.Heard = []string{}
		for _, h := range *in.Heard {
			if h = clean(h); h != "" && !strings.EqualFold(h, t.Term) {
				t.Heard = append(t.Heard, h)
			}
		}
	}
	if t.Term == "" {
		return t, httpx.Invalid("Write the name or term.", "")
	}
	for _, x := range append([]string{t.Term, t.Say}, t.Heard...) {
		if len([]rune(x)) > 60 {
			return t, httpx.Invalid("A term can have 60 characters at most.", "")
		}
	}
	if len(t.Heard) > 10 {
		return t, httpx.Invalid("A term can have 10 misheard spellings at most.", "")
	}
	for i := range list {
		if i != at && strings.EqualFold(list[i].Term, t.Term) {
			return t, httpx.Err(409, "term_exists", "“"+list[i].Term+"” is already in the list.", "Change that entry.")
		}
	}
	if at >= 0 {
		list[at] = t
	} else {
		if len(list) >= maxTerms {
			return t, httpx.Err(409, "too_many_terms", "The list is full (200 terms).", "Delete one that you don't need.")
		}
		list = append(list, t)
	}
	return t, s.saveTerms(ctx, list)
}

func (s *Glossary) DeleteTerm(ctx context.Context, id string) error {
	s.editMu.Lock()
	defer s.editMu.Unlock()
	list, err := s.Terms(ctx)
	if err != nil {
		return err
	}
	for i := range list {
		if list[i].ID == id {
			return s.saveTerms(ctx, append(list[:i], list[i+1:]...))
		}
	}
	return nil
}

func clean(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

func (s *Glossary) keyterms(ctx context.Context, bot domain.Bot, call []string, terms []Term) []string {
	list := append([]string{"Acorn", bot.Name}, call...)
	for _, t := range terms {
		list = append(list, t.Term)
	}
	if bots, err := s.store.Bots(ctx); err == nil {
		for _, b := range bots {
			list = append(list, b.Name)
		}
	}
	out, seen := []string{}, map[string]bool{}
	for _, t := range list {
		k := strings.ToLower(t)
		if t == "" || seen[k] || len([]rune(t)) > maxKeyterm || len(out) == maxKeyterms {
			continue
		}
		seen[k] = true
		out = append(out, t)
	}
	return out
}

func termsNote(terms []Term) string {
	if len(terms) == 0 {
		return ""
	}
	names := make([]string, 0, len(terms))
	for _, t := range terms {
		names = append(names, t.Term)
	}
	return "\n# Names and terms\n\nThe user's words for speech recognition. When you hear something that sounds like one of them, it is most likely meant. Write them exactly like this: " +
		strings.Join(names, ", ") + ".\n"
}

func Pronounce(text string, terms []Term) string {
	m := map[string]string{}
	for _, t := range terms {
		if t.Say != "" {
			m[t.Term] = t.Say
		}
	}
	return replaceWords(text, m)
}

func Correct(text string, terms []Term) string {
	m := map[string]string{}
	for _, t := range terms {
		for _, h := range t.Heard {
			m[h] = t.Term
		}
	}
	return replaceWords(text, m)
}

func replaceWords(text string, m map[string]string) string {
	if len(m) == 0 || text == "" {
		return text
	}
	keys := make([]string, 0, len(m))
	by := map[string]string{}
	for k, v := range m {
		keys = append(keys, k)
		by[strings.ToLower(k)] = v
	}
	sort.Slice(keys, func(i, j int) bool {
		if len(keys[i]) != len(keys[j]) {
			return len(keys[i]) > len(keys[j])
		}
		return keys[i] < keys[j]
	})
	for i, k := range keys {
		keys[i] = regexp.QuoteMeta(k)
	}
	re := regexp.MustCompile(`(?i)` + strings.Join(keys, "|"))
	var b strings.Builder
	last := 0
	for _, at := range re.FindAllStringIndex(text, -1) {
		if !wordEdge(text, at[0]) || !wordEdge(text, at[1]) {
			continue
		}
		b.WriteString(text[last:at[0]])
		b.WriteString(by[strings.ToLower(text[at[0]:at[1]])])
		last = at[1]
	}
	return b.String() + text[last:]
}

func wordEdge(s string, i int) bool {
	in := func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' }
	before, _ := utf8.DecodeLastRuneInString(s[:i])
	after, _ := utf8.DecodeRuneInString(s[i:])
	return !(in(before) && in(after))
}
