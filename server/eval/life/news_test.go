package life

import "testing"

// The short life with own cases can be read and scored.
func TestNewsParses(t *testing.T) {
	s, err := Load("news")
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Asks) != 16 || len(s.Parts) != 1 {
		t.Fatalf("%d questions, %d parts", len(s.Asks), len(s.Parts))
	}
}
