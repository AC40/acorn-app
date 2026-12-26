package deps

import (
	"strings"
	"testing"
)

func TestCheck(t *testing.T) {
	type parts struct {
		Ask   func()
		Gate  interface{ Open() bool }
		Clock func()
		Name  string
	}
	missing := func(p parts) (said string) {
		defer func() {
			if x := recover(); x != nil {
				said = x.(string)
			}
		}()
		Check("door", p, "Clock")
		return ""
	}
	if got := missing(parts{Ask: func() {}}); !strings.Contains(got, "door") || !strings.Contains(got, "Gate") {
		t.Errorf("without its gate: %q", got)
	}
	if got := missing(parts{Ask: func() {}, Gate: gate{}}); got != "" {
		t.Errorf("complete, but: %q", got)
	}
}

type gate struct{}

func (gate) Open() bool { return true }
