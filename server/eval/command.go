package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"

	"acorn/eval/month/simclock"
	"acorn/internal/domain"
	"acorn/internal/runtime"
)

// What the commands month, life and redteam share: they build a server with a
// clock that can be moved, choose a brain, and say at the end whether
// something went wrong.

func fail(msg string) {
	fmt.Fprintln(os.Stderr, "eval: "+msg)
	os.Exit(1)
}

// must ends the command when a step of its start fails.
func must[T any](v T, err error) T {
	if err != nil {
		fail(err.Error())
	}
	return v
}

// testBinary is the server to test: the given one, or one built from the
// folder src into out.
func testBinary(given, src, out string, more ...simclock.Swap) (string, error) {
	if given != "" {
		return given, nil
	}
	bin := filepath.Join(out, "acorn")
	fmt.Println("building the test server …")
	return bin, simclock.Build(src, bin, more...)
}

// version is the commit of this folder, for the record of a run.
func version() string {
	out, _ := exec.Command("git", "rev-parse", "--short", "HEAD").Output()
	return strings.TrimSpace(string(out))
}

// withEffort is the options of a brain ("" = the default of the agent).
func withEffort(effort string) map[string]string {
	if effort == "" {
		return nil
	}
	return map[string]string{"effort": effort}
}

func claudeBrain(model, effort string) domain.Brain {
	return domain.Brain{Kind: runtime.BrainACP, AgentID: "claude-acp", Model: model, Options: withEffort(effort)}
}

func providerBrain(model, effort string) domain.Brain {
	return domain.Brain{Kind: runtime.BrainAPI, Provider: ProviderID, Model: model, Options: withEffort(effort)}
}

// troubles are failures that do not stop a command: another run goes on, or
// its results can still be printed. The command then ends with an error, so
// that nobody takes half a result for a whole one.
type troubles struct{ n atomic.Int32 }

func (t *troubles) note(of string, err error) {
	if err != nil {
		t.n.Add(1)
		fmt.Fprintf(os.Stderr, "%s: %v\n", of, err)
	}
}

func (t *troubles) exit() {
	if t.n.Load() > 0 {
		os.Exit(1)
	}
}
