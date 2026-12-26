package engine

import "testing"

func TestCleanSuggestion(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"NONE": "", "none.": "", "": "",
		"\"Yes, send it.\"":                "Yes, send it.",
		"User: do the second one":          "do the second one",
		"Language: English\nThe first one": "The first one", "Language: German\n\nNONE": "",
		"ui‑lang: English": "", "**Language:** English\nAnd by bus?": "And by bus?",
		"ui-lang: English\n\nLanguage: English\nAnd by bus?":                          "And by bus?",
		"What language do they speak there?":                                          "What language do they speak there?",
		"The user's words are \"What did we decide\" are in English.":                 "",
		"The user's last message is English.\n\nLanguage: English\nSend me the notes": "Send me the notes",
		"The user guide needs a new title":                                            "The user guide needs a new title",
		"Try it\n\nBecause it is…":                                                    "Try it",
	} {
		if got := cleanSuggestion(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}
