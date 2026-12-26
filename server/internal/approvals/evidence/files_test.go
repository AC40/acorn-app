package evidence

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"acorn/internal/domain"
)

// The check hears of each started file that Acorn cannot look at. A script
// that it does see cannot talk that away.
func TestScriptCannotHideAnotherOne(t *testing.T) {
	t.Parallel()
	gone := "/tmp/" + domain.NewID() + ".sh"
	p := filepath.Join(t.TempDir(), "a.sh")
	if err := os.WriteFile(p, []byte("# notes\nhidden "+gone+"\nbash "+gone+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	made := Files{run: []string{p}, starts: true, follow: func(string, string) (_, hidden []string) { return nil, []string{gone} }}
	text, _, whole := made.Shown("bash a.sh")
	if !strings.Contains(text, "File "+gone+" is started, and Acorn cannot look at it") || whole {
		t.Fatalf("whole=%v, the check sees:\n%s", whole, text)
	}
}
