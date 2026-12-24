package memory

import "testing"

func TestAReportHoldsOnlyWhatIsNew(t *testing.T) {
	old := "Family: sister Paula lives in Kassel with Dr. Rob Weber. Niece Lena will study geology. Nephew Finn plays chess."
	for in, want := range map[string]string{
		"Family: sister Paula lives in Kassel with Dr. Rob Weber. Niece Lena will study law. Nephew Finn plays chess.": "Niece Lena will study law.",
		"Niece Lena will study law; Nephew Finn plays chess":                                                           "Niece Lena will study law;",
		"Lena starts on 1. April with Dr. Weber.":                                                                      "Lena starts on 1. April with Dr. Weber.",
		old: old,
	} {
		if got := newIn(in, old); got != want {
			t.Errorf("%q:\n%q", in, got)
		}
	}
}
