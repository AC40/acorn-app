package life

import (
	"os"
	"testing"
)

// TestLint prints every fault of one file: LINT=file go test -run TestLint
func TestLint(t *testing.T) {
	p := os.Getenv("LINT")
	if p == "" {
		t.Skip("set LINT to a file")
	}
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 1; i++ {
		if _, err := Parse(string(b)); err != nil {
			t.Error(err)
		}
	}
}
