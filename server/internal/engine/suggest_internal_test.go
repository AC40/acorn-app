package engine

import "testing"

func TestSmallModel(t *testing.T) {
	for _, c := range []struct {
		ids  []string
		cur  string
		want string
	}{
		{[]string{"default", "sonnet", "haiku"}, "sonnet", "haiku"},
		{[]string{"claude-3-5-haiku-20241022", "claude-haiku-4-5-20251001", "claude-haiku-4-5", "claude-opus-4-8"}, "claude-opus-4-8", "claude-haiku-4-5"},
		{[]string{"gpt-4o-mini", "gpt-5.4-mini", "o4-mini", "gpt-5.4-nano", "gpt-4o-mini-transcribe"}, "gpt-5.4", "gpt-5.4-mini"},
		{[]string{"gemini-3-pro", "gemini-3-flash", "gemini-2.5-flash", "gemini-3-flash-image"}, "gemini-3-pro", "gemini-3-flash"},
		{[]string{"openai/gpt-5-mini", "anthropic/claude-haiku-4.5"}, "anthropic/claude-opus-4.8", "anthropic/claude-haiku-4.5"},
		{[]string{"llama3:70b"}, "llama3:70b", "llama3:70b"},
		{nil, "", ""},
	} {
		if got := smallModel(c.ids, c.cur); got != c.want {
			t.Errorf("%v of %s: %q, want %q", c.ids, c.cur, got, c.want)
		}
	}
}

func TestCleanSuggestion(t *testing.T) {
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
