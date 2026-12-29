package life

import (
	"strings"
	"testing"

	"acorn/eval/month"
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
		{"a question about what the user takes back", set + told + "#chat d3 08:00 forget=anna.tel\nForget her number\n#q x kind=plain part=1 fact=anna.tel\nWhich number?", "takes back"},
		{"a person whose name its expression misses", set + strings.Replace(told, "#who anna re=anna", "#who anna re=cousin name=Anna", 1), "give its #who or #key a say="},
		{"a joke that its expression misses", set + told + "#chat d3 08:00 id=c\nhaha\n#joke j chat=c what=\"she sells the car\" mem=vegan", "line 8: "},
	} {
		if s, err := Parse(c.src); err == nil || s != nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: got %v, want an error with %q", c.name, err, c.want)
		}
	}
}

func TestAWishToForgetIsPlayedAndNotScored(t *testing.T) {
	s, err := Parse("#set x user=\"U\" mail=u@x.example zone=Europe/Berlin start=2027-03-01\n#who anna re=anna\n#part 1 end=\"d28 23:00\"\n" +
		"#chat d2 08:00\n[[anna.tel: 0151 2233]]\n#chat d3 08:00 forget=anna.tel\nForget the number of Anna\n#q x part=1 kind=forget fact=anna.tel\nWhich number?")
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Asks) != 0 {
		t.Errorf("the question is asked: %+v", s.Asks[0])
	}
	if steps := s.Parts[0].Steps; len(steps) != 2 || steps[1].Kind != month.EventChat || steps[1].Events[0].Text != "Forget the number of Anna" {
		t.Errorf("the user does not say it: %+v", steps)
	}
	if sc := ScoreRecord(s, Scripted{s, "forgetful"}.Record(), Rules{}); sc.Kept[1].Of != 0 {
		t.Errorf("a fact that the user takes back must stay in the memory: %+v", sc.Kept)
	}
}
