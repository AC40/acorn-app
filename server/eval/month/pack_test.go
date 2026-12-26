package month

import (
	"strings"
	"testing"
)

func TestUnpackReadsWhatPackWrote(t *testing.T) {
	src := strings.Repeat("#chat c1 d1 08:00\nGrüße\n", 50)
	b := Pack(src)
	if got, err := Unpack(b); err != nil || got != src {
		t.Errorf("%v %.40q", err, got)
	}
	if strings.Contains(string(b), "chat") {
		t.Error("a search finds the text of a packed set")
	}
}
