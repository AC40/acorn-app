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

func fail(msg string) {
	fmt.Fprintln(os.Stderr, "eval: "+msg)
	os.Exit(1)
}

func must[T any](v T, err error) T {
	if err != nil {
		fail(err.Error())
	}
	return v
}

func testBinary(given, src, out string, more ...simclock.Swap) (string, error) {
	if given != "" {
		return given, nil
	}
	bin := filepath.Join(out, "acorn")
	fmt.Println("building the test server …")
	return bin, simclock.Build(src, bin, more...)
}

func version() string {
	out, _ := exec.Command("git", "rev-parse", "--short", "HEAD").Output()
	return strings.TrimSpace(string(out))
}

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
