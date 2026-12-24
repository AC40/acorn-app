package voice

import (
	"context"
	"encoding/json"
	"regexp"
	"sort"
	"strings"
	"sync"
	"unicode"

	"acorn/internal/domain"
	"acorn/internal/store"
)

// Names and terms that speech should know: how a word is written (what
// hearing should produce), how it is spoken (what the voice should say), and
// what it is usually misheard as.

// Term is one of them.
type Term struct {
	ID   string `json:"id"`
	Term string `json:"term"`
	// Say is how to pronounce it, spelled as it sounds ("" = as written).
	Say string `json:"say"`
	// Heard are spellings that speech recognition writes instead.
	Heard []string `json:"heard"`
}

// TermInput makes or changes a term.
type TermInput struct {
	Term  *string   `json:"term"`
	Say   *string   `json:"say"`
	Heard *[]string `json:"heard"`
}

const (
	termsKey = "voice_terms"
	maxTerms = 200
	// maxKeyterms and maxKeyterm are the limits of ElevenLabs' live
	// recognition.
	maxKeyterms = 50
	maxKeyterm  = 20
)

// Glossary is the list of names and terms. It needs no voice calls: dictation
// and reading aloud on the device use it as well.
type Glossary struct {
	store *store.Store
	mu    sync.Mutex // one change at a time
}

// NewGlossary returns the list kept in st.
func NewGlossary(st *store.Store) *Glossary { return &Glossary{store: st} }

// Terms lists the terms by name.
func (s *Glossary) Terms(ctx context.Context) ([]Term, error) {
	raw, err := s.store.Setting(ctx, termsKey)
	out := []Term{}
	if err != nil || raw == "" {
		return out, err
	}
	if json.Unmarshal([]byte(raw), &out) != nil {
		return []Term{}, nil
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

// SaveTerm adds a term (id "") or changes one.
func (s *Glossary) SaveTerm(ctx context.Context, id string, in TermInput) (Term, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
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
			return t, &Error{404, "not_found", "That term is not in the list any more.", ""}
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
		return t, &Error{400, "invalid_input", "Write the name or term.", ""}
	}
	for _, x := range append([]string{t.Term, t.Say}, t.Heard...) {
		if len([]rune(x)) > 60 {
			return t, &Error{400, "invalid_input", "A term can have 60 characters at most.", ""}
		}
	}
	if len(t.Heard) > 10 {
		return t, &Error{400, "invalid_input", "A term can have 10 misheard spellings at most.", ""}
	}
	for i := range list {
		if i != at && strings.EqualFold(list[i].Term, t.Term) {
			return t, &Error{409, "term_exists", "“" + list[i].Term + "” is already in the list.", "Change that entry."}
		}
	}
	if at >= 0 {
		list[at] = t
	} else {
		if len(list) >= maxTerms {
			return t, &Error{409, "too_many_terms", "The list is full (200 terms).", "Delete one that you don't need."}
		}
		list = append(list, t)
	}
	return t, s.saveTerms(ctx, list)
}

// DeleteTerm removes a term.
func (s *Glossary) DeleteTerm(ctx context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	list, err := s.Terms(ctx)
	if err != nil {
		return err
	}
	for i := range list {
		if list[i].ID == id {
			return s.saveTerms(ctx, append(list[:i], list[i+1:]...))
		}
	}
	return nil // already gone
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

// keyterms are what live recognition listens for: the bot, Acorn, the call
// words, the terms and the other bots, as many as it takes.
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

// termsNote tells the talking model how names are written.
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

// Pronounce spells the terms the way they sound, for a voice.
func Pronounce(text string, terms []Term) string {
	m := map[string]string{}
	for _, t := range terms {
		if t.Say != "" {
			m[t.Term] = t.Say
		}
	}
	return replaceWords(text, m)
}

// Correct writes the terms the way the user does, after recognition.
func Correct(text string, terms []Term) string {
	m := map[string]string{}
	for _, t := range terms {
		for _, h := range t.Heard {
			m[h] = t.Term
		}
	}
	return replaceWords(text, m)
}

// replaceWords replaces whole words, whatever their case, longest first and
// in one pass, so that a replacement is never replaced again.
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
	re, err := regexp.Compile(`(?i)` + strings.Join(keys, "|"))
	if err != nil {
		return text
	}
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

// wordEdge reports whether no word runs across position i.
func wordEdge(s string, i int) bool {
	in := func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' }
	before, after := false, false
	for _, r := range s[:i] {
		before = in(r) // the last one stays
	}
	for _, r := range s[i:] {
		after = in(r)
		break
	}
	return !(before && after)
}
