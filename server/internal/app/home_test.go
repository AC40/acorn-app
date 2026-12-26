package app

import (
	"os"
	"os/user"
	"slices"
	"testing"

	"acorn/internal/store"
)

// A service manager can start the server without HOME. The bots must not see
// the home folder then either.
func TestTheHomeIsHiddenWithoutHOME(t *testing.T) {
	u, err := user.Current()
	if err != nil || u.HomeDir == "" {
		t.Skip("this user has no home folder")
	}
	t.Setenv("HOME", "")
	os.Unsetenv("HOME")
	a, err := New(t.Context(), Options{DataDir: t.TempDir(), Sealer: store.NewDevSealer(), Full: true, AgentHome: t.TempDir(), RegistryURL: "-", SandboxMode: "off"})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	args := a.Sandbox.Args(t.TempDir())
	if i := slices.Index(args, u.HomeDir); i < 1 || args[i-1] != "--tmpfs" {
		t.Errorf("%s stays open: %v", u.HomeDir, args)
	}
}
