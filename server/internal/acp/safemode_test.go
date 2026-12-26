package acp

import (
	"context"
	"strings"
	"testing"

	"acorn/internal/runtime"
)

// An agent whose tool calls come to Acorn through a hook gets full access only
// with that hook, and no session when it cannot be held back.
func TestSafeMode(t *testing.T) {
	const (
		both = "FAKE_MODES=read-only full"
		// A mode whose name only contains that of the safe one is another mode.
		noSafe = "FAKE_MODES=full not-read-only"
	)
	for name, c := range map[string]struct {
		env  []string
		mode string // that the user has chosen
		bare bool
		want string // "" = the session does not open
	}{
		"hook trusted":                    {env: []string{both, "FAKE_HOOK=trusted"}, want: "full"},
		"hook trusted, other mode chosen": {env: []string{both, "FAKE_HOOK=trusted"}, mode: "auto", want: "auto"},
		"hook not trusted":                {env: []string{both, "FAKE_HOOK=untrusted"}, want: "read-only"},
		"hook not trusted, full chosen":   {env: []string{both, "FAKE_HOOK=untrusted"}, mode: "full", want: "read-only"},
		"without tools":                   {env: []string{both, "FAKE_HOOK=trusted"}, bare: true, want: "read-only"},
		"no safe mode, hook trusted":      {env: []string{noSafe, "FAKE_HOOK=trusted"}, want: "full"},
		"no safe mode, hook not trusted":  {env: []string{noSafe, "FAKE_HOOK=untrusted"}},
		"no safe mode, without tools":     {env: []string{noSafe, "FAKE_HOOK=trusted"}, bare: true},
		"the safe mode cannot be set":     {env: []string{both, "FAKE_HOOK=untrusted", "FAKE_MODE_FAILS=1"}},
		"the mode of Acorn cannot be set": {env: []string{both, "FAKE_HOOK=trusted", "FAKE_MODE_FAILS=1"}},
	} {
		t.Run(name, func(t *testing.T) {
			b := runtime.Brain{Kind: "acp", AgentID: "fake"}
			if c.mode != "" {
				b.Options = map[string]string{"mode": c.mode}
			}
			h := &recHost{}
			r := New(b, Options{AgentID: "fake", Command: fakeCommand(t, c.env...), DefaultMode: "full",
				HookList: "_fake/hooks/list", HookCommand: "acorn hook", SafeMode: "read-only"})
			t.Cleanup(func() { r.Close() })
			_, _, err := r.Open(context.Background(), runtime.SessionConfig{WorkDir: t.TempDir(), Bare: c.bare}, h)
			if c.want == "" {
				if err == nil {
					t.Fatal("the session opened")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			mode := func() string {
				res, err := r.Prompt(context.Background(), say("hi"))
				if err != nil {
					t.Fatal(err)
				}
				return res.FinalText
			}
			if got := mode(); !strings.Contains(got, "mode="+c.want+" ") {
				t.Fatalf("want %s: %s", c.want, got)
			}
			// A change of the brain does not lift the safe mode.
			if c.want == "read-only" {
				if err := r.SetModel(context.Background(), "sonnet", map[string]string{"mode": "full"}); err != nil {
					t.Fatal(err)
				}
				if got := mode(); !strings.Contains(got, "model=sonnet") || !strings.Contains(got, "mode=read-only ") {
					t.Fatalf("after a change of the brain: %s", got)
				}
			}
		})
	}
}
