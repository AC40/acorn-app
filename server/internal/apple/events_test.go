package apple

import (
	"strings"
	"testing"
)

func TestErrorsForTheUser(t *testing.T) {
	for in, want := range map[string]string{
		"Calendar is turned off in Acorn on Mac. Tell the user: open Acorn on Mac, go to X and turn on Calendar.":                  "Calendar is turned off in Acorn on Mac. Open Acorn on Mac, go to X and turn on Calendar.",
		howToOffer(Calendar) + ". Tell the user this.":                                                                             strings.Replace(howToOffer(Calendar), "The user turns it on", "Turn it on", 1) + ".",
		"Phone cannot be reached. Tell the user: unlock Phone, open Acorn, keep it open, and say when it is open. Then try again.": "Phone cannot be reached. Unlock Phone, open Acorn, keep it open.",
		"Acorn on Mac is too old for this. Tell the user to update it.":                                                            "Acorn on Mac is too old for this. Update it.",
	} {
		if got := forUser(modelError{in}).Error(); got != want {
			t.Errorf("%q\nwant %q", got, want)
		}
	}
}
