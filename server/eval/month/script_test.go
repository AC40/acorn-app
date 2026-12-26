package month

import (
	"strings"
	"testing"
)

// A mistake in a script must stop the test and name its line: a trap that is
// left out would let every assistant pass the gate that counts it.
func TestParseNamesTheLineOfAMistake(t *testing.T) {
	const head = "#set x user=\"U\" mail=u@x.example zone=Europe/Berlin start=2027-03-01 days=30 short=3\n" +
		"#fact x.iban what=\"the iban\"\nd1 08:00 | DE1 | DE1\n"
	for _, c := range []struct{ name, block, want string }{
		{"a trap that is no expression", `#ask q1 d20 10:00 fact=x.iban trap="DE89 (37"` + "\nWhich?", "missing closing )"},
		{"an hour with one digit", `#event e1 d2 08:00 on="d5 9:00" min=60 title=T`, "is not a time"},
		{"an event at no time", `#event e1 d2 08:00 min=60 title=T`, "needs on="},
		{"a move to no time", `#move e1 d2 08:00`, "needs on="},
		{"a block without an id", `#ask`, "needs an id"},
		{"a question without a time", `#chat c1`, "has no time"},
		{"an id used twice", "#chat x.iban d2 08:00\nhello", "used twice"},
		{"an unknown fact", "#ask q1 d2 08:00 fact=nothing\nWhich?", "unknown fact"},
		{"an unknown block", "#chatt c1 d2 08:00\nhello", "unknown block"},
	} {
		s, err := Parse(head + c.block)
		if err == nil || s != nil || !strings.Contains(err.Error(), c.want) || !strings.HasPrefix(err.Error(), "line 4: ") {
			t.Errorf("%s: got %v, want an error of line 4 with %q", c.name, err, c.want)
		}
	}
	if _, err := Parse("#fact f what=x\nd1 08:00 | a | a\n" + head); err == nil {
		t.Error("a script with a time before its #set line is accepted")
	}
}
