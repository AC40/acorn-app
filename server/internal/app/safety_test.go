package app

import "testing"

func TestHasWord(t *testing.T) {
	for _, c := range []struct {
		s, word string
		want    bool
	}{
		{"gemini-4-neon", "mini", false}, {"Gemini Neon", "mini", false}, {"gpt-6-mini", "mini", true},
		{"claude-haiku-5-5", "haiku", true}, {"Haiku 5.5", "haiku", true}, {"google/gemini-4-flash:free", "flash", true},
		{"luna2", "luna", false},
	} {
		if got := hasWord(c.s, c.word); got != c.want {
			t.Errorf("%q in %q: %v", c.word, c.s, got)
		}
	}
}
