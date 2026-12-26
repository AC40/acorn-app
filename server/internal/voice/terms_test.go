package voice

import "testing"

func TestCorrectReplacesWholeWords(t *testing.T) {
	terms := []Term{{Term: "Müller", Heard: []string{"miller", "mue ller"}}, {Term: "Acorn", Heard: []string{"a corn", "corn"}}}
	for in, want := range map[string]string{
		"Miller":                   "Müller",
		"Ask Miller, not Millers.": "Ask Müller, not Millers.",
		"émiller miller_1":         "émiller miller_1", // a letter with an accent goes on
		"a corn and a MUE LLER":    "Acorn and a Müller",
		"":                         "",
	} {
		if got := Correct(in, terms); got != want {
			t.Errorf("Correct(%q) = %q, want %q", in, got, want)
		}
	}
}
