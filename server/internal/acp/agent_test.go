package acp

import (
	"context"
	"strings"
	"testing"

	"acorn/internal/runtime"
)

func TestBuildEnvLeavesOutTheKeys(t *testing.T) {
	got := strings.Join(BuildEnv([]string{"PATH=/bin", "ACORN_MASTER_KEY=a", "ACORN_LIVEKIT_KEY=b", "ACORN_LIVEKIT_SECRET=c"}), " ")
	if !strings.Contains(got, "PATH=/bin") || strings.Contains(got, "ACORN_MASTER_KEY") || strings.Contains(got, "LIVEKIT") {
		t.Error(got)
	}
}

func TestOperatorVariablesReachTheAgent(t *testing.T) {
	r := openFake(t, runtime.SessionConfig{}, runtime.Brain{Kind: "acp"}, &recHost{}, "ANTHROPIC_BASE_URL=http://proxy")
	res, err := r.Prompt(context.Background(), say("hi"))
	if err != nil || !strings.Contains(res.FinalText, "url=http://proxy]") {
		t.Fatalf("%q %v", res.FinalText, err)
	}
}
