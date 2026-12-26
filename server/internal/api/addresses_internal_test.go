package api

import (
	"testing"

	"acorn/internal/auth"
)

// The same numbers are in AcornKitTests/ServerRouteTests.swift: both sides
// must make the same code of them.
func TestProofVector(t *testing.T) {
	if got := serverProof(auth.HashToken("acd_test"), "AAAA"); got != "Hb8PHT1ZSHXQE/9pTxNq7Zl4y5f5MRb6oawUqH7CeS4=" {
		t.Fatal(got)
	}
}
