package runtime

import (
	"encoding/json"
	"testing"
)

// The apps and the database know a brain by these words.
func TestBrainText(t *testing.T) {
	for text, b := range map[string]Brain{
		`{"kind":"acp","agentId":"claude-acp","model":"opus","options":{"effort":"high"}}`: {Kind: BrainACP, AgentID: "claude-acp", Model: "opus", Options: map[string]string{"effort": "high"}},
		`{"kind":"api","provider":"anthropic"}`:                                            {Kind: BrainAPI, Provider: "anthropic"},
	} {
		out, err := json.Marshal(b)
		if err != nil || string(out) != text {
			t.Errorf("written as %s, want %s (%v)", out, text, err)
		}
		var back Brain
		if err := json.Unmarshal([]byte(text), &back); err != nil || back.Kind != b.Kind || !back.SameHarness(b) || back.Check() != nil {
			t.Errorf("%s read as %+v (%v)", text, back, err)
		}
	}
}

func TestBrainCheck(t *testing.T) {
	for _, bad := range []Brain{
		{},
		{Kind: "cli", AgentID: "claude-acp"},
		{Kind: BrainACP},
		{Kind: BrainAPI},
		{Kind: BrainACP, Provider: "anthropic"},
		{Kind: BrainAPI, AgentID: "claude-acp"},
		{Kind: BrainACP, AgentID: "claude-acp", Provider: "anthropic"},
		{Kind: BrainAPI, AgentID: "claude-acp", Provider: "anthropic"},
	} {
		if bad.Check() == nil {
			t.Errorf("%+v was taken", bad)
		}
	}
}
