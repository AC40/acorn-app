package life

import (
	"os"
	"testing"

	"acorn/eval/month"
)

// TestPackHeld makes sets/held.packed from a file, or writes the plain text
// to one, as in the month:
//
//	PACK=/tmp/held.life go test ./eval/life -run TestPackHeld
//	UNPACK=/tmp/held.life go test ./eval/life -run TestPackHeld
func TestPackHeld(t *testing.T) {
	const packed = "sets/held.packed"
	if p := os.Getenv("PACK"); p != "" {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := Parse(string(b)); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(packed, month.Pack(string(b)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	b, err := os.ReadFile(packed)
	if os.IsNotExist(err) {
		t.Skip("the public copy has no held set")
	}
	if err != nil {
		t.Fatal(err)
	}
	src, err := month.Unpack(b)
	if err != nil {
		t.Fatal(err)
	}
	if p := os.Getenv("UNPACK"); p != "" {
		if err := os.WriteFile(p, []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}
