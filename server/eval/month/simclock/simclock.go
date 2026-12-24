// Package simclock builds an Acorn server whose clock a test can move.
//
// Nothing in the product knows about it. `go build -overlay` swaps the
// standard library's time.go for a copy with an offset, and adds one file to
// cmd/acorn (clock.go.txt) that sets the offset from a pipe held by the
// parent process. So every time.Now, time.Since and time.Until of the server
// moves, also in code that is not written yet, and a normal build has neither
// the offset nor a way to set it.
package simclock

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

//go:embed clock.go.txt
var clockFile string

// Patch returns the text of the standard library's time.go with an offset.
// It fails when a Go version has other code at one of the places.
func Patch(src string) (string, error) {
	for _, r := range []struct{ old, new string }{
		{"import (\n", "import (\n\t\"sync/atomic\"\n"},
		{"\tsec, nsec, mono := runtimeNow()\n\tif mono == 0 {\n", "\tsec, nsec, mono := runtimeNow()\n\tsec += simOffset.Load()\n\tif mono == 0 {\n"},
		{"\tmono -= startNano\n\tsec += unixToInternal - minWall\n", "\tmono += simOffset.Load()*1e9 - startNano\n\tsec += unixToInternal - minWall\n"},
		{"subMono(runtimeNano()-startNano, t.ext)", "subMono(runtimeNano()+simOffset.Load()*1e9-startNano, t.ext)"},
		{"subMono(t.ext, runtimeNano()-startNano)", "subMono(t.ext, runtimeNano()+simOffset.Load()*1e9-startNano)"},
	} {
		if n := strings.Count(src, r.old); n != 1 {
			return "", fmt.Errorf("simclock: this Go version has %d places like %q in time.go, want 1; adapt Patch", n, r.old)
		}
		src = strings.Replace(src, r.old, r.new, 1)
	}
	return src + `
// simOffset moves the clock of a test build, in seconds.
var simOffset atomic.Int64

// SimOffset returns the offset in seconds.
func SimOffset() int64 { return simOffset.Load() }

// SimSet sets the offset in seconds.
func SimSet(sec int64) { simOffset.Store(sec) }
`, nil
}

// Swap replaces a piece of a file of the product in the test build.
type Swap struct {
	File, Old, New string
	// Optional: older versions do not have the place.
	Optional bool
}

// Loops are the places of the product that sleep until the next thing is due.
// A sleeping loop does not see that the clock was moved, so in the test build
// each looks at the clock five times a second. This changes when a loop looks
// and never what it does. A new scheduler that sleeps longer than a second
// belongs here.
var Loops = []Swap{
	{File: "internal/routines/routines.go", Old: "const maxSleep = time.Minute", New: "const maxSleep = 200 * time.Millisecond"},
	// The disk keeps the real time.
	{File: "internal/approvals/review.go", Old: "func wallNow() time.Time { return time.Now() }", New: "func wallNow() time.Time { return time.Now().Add(-time.Duration(time.SimOffset()) * time.Second) }", Optional: true},
}

// fence is what keeps a bot under test away from the real account behind the
// shared Claude sign-in (internal/agents/profiles.go). A version without it
// must not live an invented month.
const fence = `"tools": claudeTools, "disallowedTools": claudeAccountTools`

// Build compiles cmd/acorn of the module in serverDir with a movable clock.
// more holds what another test changes besides.
func Build(serverDir, out string, more ...Swap) error {
	root, err := exec.Command("go", "env", "GOROOT").Output()
	if err != nil {
		return err
	}
	tmp, err := os.MkdirTemp("", "simclock")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	std := filepath.Join(strings.TrimSpace(string(root)), "src", "time", "time.go")
	src, err := os.ReadFile(std)
	if err != nil {
		return err
	}
	patched, err := Patch(string(src))
	if err != nil {
		return err
	}
	dir, err := filepath.Abs(serverDir)
	if err != nil {
		return err
	}
	if p, err := os.ReadFile(filepath.Join(dir, "internal", "agents", "profiles.go")); err != nil || !strings.Contains(string(p), fence) {
		return fmt.Errorf("simclock: this version offers its bots the tools of the real Claude account; it must not run here")
	}
	files := map[string]string{std: patched, filepath.Join(dir, "cmd", "acorn", "zz_simclock.go"): clockFile}
	for _, l := range append(append([]Swap{}, Loops...), more...) {
		p := filepath.Join(dir, filepath.FromSlash(l.File))
		src, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		n := strings.Count(string(src), l.Old)
		if n == 0 && l.Optional {
			continue
		}
		if n != 1 {
			return fmt.Errorf("simclock: %s has %d places like %q, want 1; adapt Loops", l.File, n, l.Old)
		}
		files[p] = strings.Replace(string(src), l.Old, l.New, 1)
	}
	replace := map[string]string{}
	for target, text := range files {
		p := filepath.Join(tmp, filepath.Base(target))
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			return err
		}
		replace[target] = p
	}
	raw, _ := json.Marshal(map[string]any{"Replace": replace})
	overlay := filepath.Join(tmp, "overlay.json")
	if err := os.WriteFile(overlay, raw, 0o644); err != nil {
		return err
	}
	cmd := exec.Command("go", "build", "-overlay", overlay, "-o", out, "./cmd/acorn")
	cmd.Dir = dir
	if b, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("build the test server: %v\n%s", err, b)
	}
	return nil
}
