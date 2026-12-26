package memory

import (
	"bytes"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"acorn/internal/domain"
	"acorn/internal/store"
)

// Gone stands where a forgotten word was.
const Gone = "[forgotten]"

// goneMessage stands for a message that is hidden as a whole.
const goneMessage = "[The user asked you to forget this message.]"

// words finds the words of a "forget this" in a text: in capitals or not,
// with any white space, and only as whole words, so that forgetting 509 does
// not touch 5093.
type words []word

type word struct {
	re   *regexp.Regexp
	part string // of it, in small letters, for a quick look
}

func newWords(list []string) words {
	var w words
	for _, x := range list {
		parts := strings.Fields(x)
		if len(parts) == 0 {
			continue
		}
		pattern, part, ok := number(x)
		if !ok {
			for _, p := range strings.FieldsFunc(x, func(r rune) bool { return unicode.IsSpace(r) || strings.ContainsRune(inJSON, r) }) {
				if len(p) > len(part) {
					part = p
				}
			}
			for i, p := range parts {
				parts[i] = alsoInJSON.Replace(regexp.QuoteMeta(p))
			}
			pattern = strings.Join(parts, `(?:\s|\\n)+`)
		}
		w = append(w, word{regexp.MustCompile(`(?i)` + pattern), strings.ToLower(part)})
	}
	return w
}

// inJSON are signs that JSON writes in another way inside a text.
const inJSON = `&<>"`

var alsoInJSON = strings.NewReplacer(`&`, `(?:&|\\u0026)`, `<`, `(?:<|\\u003c)`, `>`, `(?:>|\\u003e)`, `"`, `\\?"`)

// number: a phone number or a code of five digits and more is the same one
// with other signs between its digits: 0201 555 0142, 0201-5550142.
func number(x string) (re, first string, ok bool) {
	var d []string
	for _, r := range strings.TrimSpace(x) {
		switch {
		case r >= '0' && r <= '9':
			d = append(d, string(r))
		case !unicode.IsSpace(r) && !strings.ContainsRune("+-./,()", r):
			return "", "", false
		}
	}
	if len(d) < 5 {
		return "", "", false
	}
	return strings.Join(d, `[\s\-./,()]{0,2}`), d[0], true
}

func wordRune(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

type span struct{ from, to int }

// find lists the places of the word in s. low is s in small letters.
func (w word) find(s, low string) (out []span) {
	if !strings.Contains(low, w.part) {
		return nil
	}
	for at := 0; at < len(s); {
		m := w.re.FindStringIndex(s[at:])
		if m == nil {
			break
		}
		from, to := at+m[0], at+m[1]
		before, _ := utf8.DecodeLastRuneInString(s[:from])
		after, _ := utf8.DecodeRuneInString(s[to:])
		head, n := utf8.DecodeRuneInString(s[from:])
		tail, _ := utf8.DecodeLastRuneInString(s[:to])
		if from > 0 && wordRune(before) && wordRune(head) && !escaped(s, from) || to < len(s) && wordRune(after) && wordRune(tail) {
			at = from + n // inside a longer word
			continue
		}
		out = append(out, span{from, to})
		at = to
	}
	return out
}

// clean replaces the words. ok is false when there are none.
func (w words) clean(s string) (out string, ok bool) {
	low := strings.ToLower(s)
	var found []span
	for _, x := range w {
		found = append(found, x.find(s, low)...)
	}
	if len(found) == 0 {
		return s, false
	}
	slices.SortFunc(found, func(a, b span) int { return a.from - b.from })
	var b strings.Builder
	last := 0
	for i := 0; i < len(found); {
		one := found[i]
		for i++; i < len(found) && found[i].from < one.to; i++ {
			one.to = max(one.to, found[i].to)
		}
		b.WriteString(s[last:one.from] + Gone)
		last = one.to
	}
	return b.String() + s[last:], true
}

// escaped: the letter before is the end of a "\n" or "\u0026" in JSON.
func escaped(s string, at int) bool {
	return at >= 2 && s[at-2] == '\\' && strings.IndexByte("nrt", s[at-1]) >= 0 || at >= 6 && s[at-6:at-4] == `\u`
}

func (w words) has(s string) bool { _, ok := w.clean(s); return ok }

// json cleans the texts in a JSON value and leaves its form as it is.
func (w words) json(raw json.RawMessage) (json.RawMessage, bool) {
	// Behind a backslash can be any letter, so only a look at the texts tells.
	seen := w.has(string(raw))
	if !seen && bytes.IndexByte(raw, '\\') < 0 {
		return raw, false
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var v any
	if d.Decode(&v) != nil {
		if seen {
			return nil, true // not to be read: better nothing than the word
		}
		return raw, false
	}
	changed := false
	text := func(s string) string {
		s, ok := w.clean(s)
		changed = changed || ok
		return s
	}
	var walk func(v any) any
	walk = func(v any) any {
		switch x := v.(type) {
		case string:
			return text(x)
		case json.Number:
			if w.has(x.String()) {
				changed = true
				return 0 // still a number: whoever reads the value expects one
			}
		case []any:
			for i := range x {
				x[i] = walk(x[i])
			}
		case map[string]any:
			out := make(map[string]any, len(x))
			for k, in := range x {
				out[text(k)] = walk(in)
			}
			return out
		}
		return v
	}
	if v = walk(v); !changed {
		return raw, false
	}
	return domain.MustJSON(v), true
}

// Hidden is what a bot must not see any more. The zero value hides nothing.
type Hidden struct {
	rules []hiddenRule
}

type hiddenRule struct {
	words
	at    time.Time
	turn  string
	items []string
}

func hiddenOf(list []store.Forgotten) Hidden {
	var h Hidden
	for _, f := range list {
		h.rules = append(h.rules, hiddenRule{newWords(f.Words), f.At, f.TurnID, f.Items})
	}
	return h
}

// Item returns a message as the bot may see it.
func (h Hidden) Item(it domain.Item) domain.Item {
	it, _ = h.Look(it)
	return it
}

// Look is Item that also says whether something was hidden.
func (h Hidden) Look(it domain.Item) (domain.Item, bool) {
	changed := false
	for _, r := range h.rules {
		if it.CreatedAt.After(r.at) && (r.turn == "" || domain.Deref(it.TurnID) != r.turn) {
			continue
		}
		if slices.Contains(r.items, it.ID) {
			text := goneMessage
			it.Text, it.Data = &text, nil
			return it, true
		}
		if it.Text != nil {
			if t, ok := r.clean(*it.Text); ok {
				it.Text, changed = &t, true
			}
		}
		if d, ok := r.json(it.Data); ok {
			it.Data, changed = d, true
		}
	}
	return it, changed
}

// Items cleans a list in place.
func (h Hidden) Items(list []domain.Item) []domain.Item {
	if len(h.rules) > 0 {
		for i := range list {
			list[i] = h.Item(list[i])
		}
	}
	return list
}

// Text cleans a text that was written at a time (the zero time = long ago).
func (h Hidden) Text(at time.Time, s string) string {
	for _, r := range h.rules {
		if !at.After(r.at) {
			s, _ = r.clean(s)
		}
	}
	return s
}
