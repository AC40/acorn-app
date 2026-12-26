package sandbox

import (
	"os"
	"path/filepath"
	"testing"
)

// Nothing but the watch can answer here: there is no clock.
func TestTheWatchTellsOfANewSignIn(t *testing.T) {
	dir := t.TempDir()
	changed := make(chan struct{}, 1)
	watchNames(t.Context(), changed, func(name string) bool { return name == "auth.json" })([]string{dir})
	other := write(t, filepath.Join(dir, "settings.json"), "x")
	if err := os.Rename(other, filepath.Join(dir, "auth.json")); err != nil {
		t.Fatal(err)
	}
	<-changed
	if len(changed) != 0 {
		t.Error("it told of a name that does not matter")
	}
}
