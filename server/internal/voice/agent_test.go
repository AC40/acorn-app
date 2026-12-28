package voice

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestAgent(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("starts Python")
	}
	python := os.Getenv("ACORN_VOICE_PYTHON")
	if python == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			t.Fatal(err)
		}
		python = filepath.Join(home, ".acorn", "voice", "venv", "bin", "python")
		if _, err := os.Stat(python); err != nil {
			t.Skipf("the voice worker is not tested: no Python with its packages at %s; set ACORN_VOICE_PYTHON", python)
		}
	}
	files, err := filepath.Glob("../../voicelab/test_*.py")
	if err != nil || len(files) == 0 {
		t.Fatalf("no tests: %v", err)
	}
	for _, tests := range files {
		t.Run(filepath.Base(tests), func(t *testing.T) {
			t.Parallel()
			// go test keeps a result until a file that this process looked at changes.
			if _, err := os.Stat(tests); err != nil {
				t.Fatal(err)
			}
			cmd := exec.CommandContext(t.Context(), python, tests)
			cmd.Env = append(os.Environ(), "PYTHONDONTWRITEBYTECODE=1")
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Errorf("%v\n%s", err, out)
			}
		})
	}
}
