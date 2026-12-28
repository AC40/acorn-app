package api

import (
	"encoding/json"
	"os"
	"testing"

	"acorn/internal/auth"
)

func TestTheServerMakesTheProofTheAppsCheck(t *testing.T) {
	raw, err := os.ReadFile("../../../apple/AcornKit/Tests/Contract/server-proof.json")
	if err != nil {
		t.Fatal(err)
	}
	var shared struct{ Token, Nonce, Proof string }
	if err := json.Unmarshal(raw, &shared); err != nil {
		t.Fatal(err)
	}
	if got := serverProof(auth.HashToken(shared.Token), shared.Nonce); shared.Proof == "" || got != shared.Proof {
		t.Fatalf("made %q, the apps expect %q", got, shared.Proof)
	}
}
