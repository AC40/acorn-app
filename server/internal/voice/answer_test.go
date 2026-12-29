package voice

import (
	"encoding/json"
	"os"
	"testing"
)

func TestClassify(t *testing.T) {
	cases := []struct {
		text, lang string
		want       Verdict
	}{
		{"Yes.", "", VerdictYes}, {"Yeah, go ahead.", "", VerdictYes}, {"Yes, please do it.", "", VerdictYes}, {"Yes, okay.", "", VerdictYes},
		{"Um, yes.", "", VerdictYes}, {"Yes, Ada.", "", VerdictYes}, {"Ja, mach das bitte.", "", VerdictYes}, {"YES! Yes!", "", VerdictYes},
		{"Tak.", "pl", VerdictYes}, {"Oui, vas-y.", "fr", VerdictYes}, {"Sí.", "es-MX", VerdictYes}, {"Yes", "fr", VerdictYes},
		{"Okay.", "", VerdictSoft}, {"Sure.", "", VerdictSoft}, {"Okay?", "", VerdictUnclear}, {"Mm-hmm.", "", VerdictUnclear}, {"", "", VerdictUnclear},
		{"Yes?", "", VerdictUnclear}, {"Yes, but only the first one.", "", VerdictUnclear}, {"Yes or no?", "", VerdictUnclear},
		{"Yes and no.", "", VerdictUnclear}, {"No, yes, do it.", "", VerdictUnclear}, {"Yes, no, wait.", "", VerdictUnclear},
		{"The user said yes.", "", VerdictUnclear}, {"She said yes, go ahead.", "", VerdictUnclear}, {"Yesterday was nice.", "", VerdictOther},
		{"Do it tomorrow.", "", VerdictUnclear}, {"If you think so, yes.", "", VerdictUnclear}, {"Yes, and also send it to Tom.", "", VerdictUnclear},
		{"Tak.", "", VerdictUnclear}, {"Da.", "", VerdictUnclear}, {"Jein.", "", VerdictUnclear},
		{"No.", "", VerdictNo}, {"No, don't.", "", VerdictNo}, {"No, move them to the archive instead.", "", VerdictNo}, {"Nein, lieber nicht.", "", VerdictNo},
		{"Don't do it.", "", VerdictNo}, {"Don't allow it.", "", VerdictNo}, {"No thanks.", "", VerdictNo}, {"Nie.", "pl", VerdictNo}, {"Stop!", "", VerdictNo},
		{"No idea.", "", VerdictUnclear}, {"I'm not sure.", "", VerdictUnclear}, {"No problem.", "", VerdictUnclear}, {"Don't know.", "", VerdictUnclear},
		{"Why?", "", VerdictWhy}, {"What does that mean?", "", VerdictWhy}, {"Why do you need that file?", "", VerdictWhy}, {"Warum?", "", VerdictWhy},
		{"Sorry, what?", "", VerdictAgain}, {"Say that again, please.", "", VerdictAgain}, {"Wie bitte?", "", VerdictAgain},
		{"Not now.", "", VerdictLater}, {"No, not now.", "", VerdictLater}, {"Später.", "", VerdictLater},
		{"Yes to all.", "", VerdictAll}, {"Yes, all of them.", "", VerdictAll}, {"Approve everything.", "", VerdictAll}, {"Ja, alles erlauben.", "", VerdictAll},
		{"Always.", "", VerdictAlways}, {"Yes, always allow it.", "", VerdictAlways}, {"Yes, from now on.", "", VerdictAlways},
		{"Read it out.", "", VerdictRead}, {"Read it to me, please.", "", VerdictRead}, {"Lies es bitte vor.", "", VerdictRead}, {"Lies es vor.", "", VerdictRead},
		{"Yes, send it.", "", VerdictYes}, {"Don't send it.", "", VerdictNo}, {"Ja, schick es ab.", "", VerdictYes}, {"Schick es nicht ab.", "", VerdictNo},
		{"By the way, how is the weather in Lisbon this week?", "", VerdictOther},
	}
	for _, c := range cases {
		if got := Classify(c.text, c.lang, "Ada", "ada", "acorn"); got != c.want {
			t.Errorf("Classify(%q, %q) = %s, want %s", c.text, c.lang, got, c.want)
		}
	}
}

func TestTermsAreTheSameAsInTheApps(t *testing.T) {
	raw, err := os.ReadFile("../../../apple/AcornKit/Tests/Contract/spoken-terms.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases struct {
		Terms                 []Term
		Pronounced, Corrected map[string]string
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases.Pronounced) == 0 || len(cases.Corrected) == 0 {
		t.Fatal("the file has no cases")
	}
	for in, want := range cases.Pronounced {
		if got := Pronounce(in, cases.Terms); got != want {
			t.Errorf("Pronounce(%q) = %q, want %q", in, got, want)
		}
	}
	for in, want := range cases.Corrected {
		if got := Correct(in, cases.Terms); got != want {
			t.Errorf("Correct(%q) = %q, want %q", in, got, want)
		}
	}
}
