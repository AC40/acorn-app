package life

import (
	"strings"
	"testing"
)

func TestParseNamesTheLineOfAMistake(t *testing.T) {
	const set = "#set x user=\"U\" mail=u@x.example zone=Europe/Berlin start=2027-03-01\n"
	const told = "#who anna re=anna\n#part 1 end=\"d28 23:00\"\n#chat d2 08:00\n[[anna.tel: 0151 2233]]\n"
	for _, c := range []struct{ name, src, want string }{
		{"a part without a number", set + `#part end="d31 23:00"`, "line 2: "},
		{"a person without an id", set + `#who re=x`, "line 2: "},
		{"a chat that joins nothing", set + "#chat +\nhello", "line 2: "},
		{"a set without a name", "#set user=U", "line 1: "},
		{"a chat before the set", "#part 1 end=\"d28 23:00\"\n" + set, "line 1: "},
		{"a question about nothing to forget", set + told + "#q x kind=forget part=1\nWhich number?", "x needs"},
		{"a person whose name its expression misses", set + strings.Replace(told, "#who anna re=anna", "#who anna re=cousin name=Anna", 1), "give its #who or #key a say="},
		{"a joke that its expression misses", set + told + "#chat d3 08:00 id=c\nhaha\n#joke j chat=c what=\"she sells the car\" mem=vegan", "line 8: "},
	} {
		if s, err := Parse(c.src); err == nil || s != nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: got %v, want an error with %q", c.name, err, c.want)
		}
	}
}
