package voice

import "testing"

func TestClassify(t *testing.T) {
	cases := []struct {
		text, lang string
		want       Verdict
	}{
		// A yes: every word has to be part of it.
		{"Yes.", "", VerdictYes}, {"Yeah, go ahead.", "", VerdictYes}, {"Yes, please do it.", "", VerdictYes}, {"Yes, okay.", "", VerdictYes},
		{"Um, yes.", "", VerdictYes}, {"Yes, Ada.", "", VerdictYes}, {"Ja, mach das bitte.", "", VerdictYes}, {"YES! Yes!", "", VerdictYes},
		{"Tak.", "pl", VerdictYes}, {"Oui, vas-y.", "fr", VerdictYes}, {"Sí.", "es-MX", VerdictYes}, {"Yes", "fr", VerdictYes},
		// Not a yes.
		{"Okay.", "", VerdictSoft}, {"Sure.", "", VerdictSoft}, {"Okay?", "", VerdictUnclear}, {"Mm-hmm.", "", VerdictUnclear}, {"", "", VerdictUnclear},
		{"Yes?", "", VerdictUnclear}, {"Yes, but only the first one.", "", VerdictUnclear}, {"Yes or no?", "", VerdictUnclear},
		{"Yes and no.", "", VerdictUnclear}, {"No, yes, do it.", "", VerdictUnclear}, {"Yes, no, wait.", "", VerdictUnclear},
		{"The user said yes.", "", VerdictUnclear}, {"She said yes, go ahead.", "", VerdictUnclear}, {"Yesterday was nice.", "", VerdictOther},
		{"Do it tomorrow.", "", VerdictUnclear}, {"If you think so, yes.", "", VerdictUnclear}, {"Yes, and also send it to Tom.", "", VerdictUnclear},
		{"Tak.", "", VerdictUnclear}, {"Da.", "", VerdictUnclear}, {"Jein.", "", VerdictUnclear},
		// No.
		{"No.", "", VerdictNo}, {"No, don't.", "", VerdictNo}, {"No, move them to the archive instead.", "", VerdictNo}, {"Nein, lieber nicht.", "", VerdictNo},
		{"Don't do it.", "", VerdictNo}, {"Don't allow it.", "", VerdictNo}, {"No thanks.", "", VerdictNo}, {"Nie.", "pl", VerdictNo}, {"Stop!", "", VerdictNo},
		{"No idea.", "", VerdictUnclear}, {"I'm not sure.", "", VerdictUnclear}, {"No problem.", "", VerdictUnclear}, {"Don't know.", "", VerdictUnclear},
		// The rest.
		{"Why?", "", VerdictWhy}, {"What does that mean?", "", VerdictWhy}, {"Why do you need that file?", "", VerdictWhy}, {"Warum?", "", VerdictWhy},
		{"Sorry, what?", "", VerdictAgain}, {"Say that again, please.", "", VerdictAgain}, {"Wie bitte?", "", VerdictAgain},
		{"Not now.", "", VerdictLater}, {"No, not now.", "", VerdictLater}, {"Später.", "", VerdictLater},
		{"Yes to all.", "", VerdictAll}, {"Yes, all of them.", "", VerdictAll}, {"Approve everything.", "", VerdictAll}, {"Ja, alles erlauben.", "", VerdictAll},
		{"Always.", "", VerdictAlways}, {"Yes, always allow it.", "", VerdictAlways}, {"Yes, from now on.", "", VerdictAlways},
		{"By the way, how is the weather in Lisbon this week?", "", VerdictOther},
	}
	for _, c := range cases {
		if got := Classify(c.text, c.lang, "Ada", "ada", "acorn"); got != c.want {
			t.Errorf("Classify(%q, %q) = %s, want %s", c.text, c.lang, got, c.want)
		}
	}
}

func TestTermsInText(t *testing.T) {
	terms := []Term{{Term: "Kees", Say: "Case", Heard: []string{"kase", "case Jansen"}}, {Term: "Nguyen", Say: "Win"}, {Term: "C++", Say: "see plus plus"}, {Term: "Case", Say: "Kees"}}
	for in, want := range map[string]string{
		"Kees and nguyen met.":     "Case and Win met.", // one pass: Case is not read as Kees again
		"Keeshond, KEES's":         "Keeshond, Case's",
		"I like C++.":              "I like see plus plus.",
		"Kees_x stays":             "Kees_x stays",
		"":                         "",
		"Grüße an Nguyen, ünguyen": "Grüße an Win, ünguyen",
	} {
		if got := Pronounce(in, terms); got != want {
			t.Errorf("Pronounce(%q) = %q, want %q", in, got, want)
		}
	}
	if got := Correct("Call Kase and case jansen in this case.", terms); got != "Call Kees and Kees in this case." {
		t.Errorf("Correct = %q", got)
	}
}
