package figures

import (
	_ "embed"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"unicode"
)

//go:embed shapes.jsonl
var packed string

type ready struct {
	Names []string `json:"names"`
	design
	words [][]string
}

var library = sync.OnceValue(func() (out []ready) {
	for line := range strings.Lines(packed) {
		var r ready
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			panic("shapes.jsonl: " + err.Error())
		}
		for _, name := range r.Names {
			r.words = append(r.words, spoken(name))
		}
		out = append(out, r)
	}
	return out
})

var smallWords = strings.Fields(`a an the of some please my cute little small big capital letter number digit
	ein eine einen einem einer der die das den bitte mein meine süß süße süßer süßes klein kleine kleiner kleines
	groß große großer großes buchstabe zahl ziffer`)

func spoken(idea string) (words []string) {
	all := strings.FieldsFunc(strings.ToLower(idea), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune("&?!+#@", r)
	})
	for i, w := range all {
		if len(w) > 1 {
			w = strings.TrimRight(w, "!?")
		}
		if w != "" && !slices.Contains(smallWords, w) || i == len(all)-1 && len(words) == 0 {
			words = append(words, w)
		}
	}
	return words
}

func alike(a, b string) bool {
	if len(a) > len(b) {
		a, b = b, a
	}
	return a == b || len(a) >= 3 && slices.Contains([]string{"s", "es", "n", "en"}, strings.TrimPrefix(b, a))
}

func find(words []string) []ready {
	for _, same := range []func(a, b string) bool{func(a, b string) bool { return a == b }, alike} {
		var found []ready
		for _, r := range library() {
			if at := slices.IndexFunc(r.words, func(name []string) bool { return slices.EqualFunc(name, words, same) }); at == 0 {
				found = slices.Insert(found, 0, r)
			} else if at > 0 {
				found = append(found, r)
			}
		}
		if len(found) > 0 {
			return found[:min(wanted, len(found))]
		}
	}
	return nil
}

func near(words []string) (out []ready) {
	const most = 4
	for _, w := range slices.Backward(words) {
		for _, r := range find([]string{w}) {
			if len(out) < most && !slices.ContainsFunc(out, func(o ready) bool { return o.Names[0] == r.Names[0] }) {
				out = append(out, r)
			}
		}
	}
	return out
}

func readyFor(name string) (ready, bool) {
	i := slices.IndexFunc(library(), func(r ready) bool { return strings.EqualFold(r.Names[0], strings.TrimSpace(name)) })
	if i < 0 {
		return ready{}, false
	}
	return library()[i], true
}
