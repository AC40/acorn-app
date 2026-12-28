package sandbox

import (
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
)

func listening(t *testing.T, name string) string {
	t.Helper()
	base, err := os.UserCacheDir()
	if err != nil {
		t.Skip(err)
	}
	dir, err := os.MkdirTemp(base, "sock")
	if err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	l, err := net.Listen("unix", filepath.Join(dir, name))
	if err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() { l.Close() })
	return filepath.Join(dir, name)
}

func TestSandboxHidesContainerSockets(t *testing.T) {
	data, sock := t.TempDir(), listening(t, "docker.sock")
	t.Setenv("DOCKER_HOST", "unix://"+sock)
	for _, show := range []bool{false, true} {
		sb := usable(t, Config{DataDir: data, ShowDocker: show})
		name, args := sb.For(filepath.Join(data, "bots", "ann"))("/bin/sh", []string{"-c", "test -S " + sock})
		if open := exec.Command(name, args...).Run() == nil; open != show {
			t.Errorf("ShowDocker %v: socket there: %v", show, open)
		}
	}
}

func TestALimitedBotReachesNoSocketWithASpaceInItsName(t *testing.T) {
	sock := listening(t, "a b  c.sock")
	sb := usable(t, Config{DataDir: t.TempDir()})
	if got, err := sb.openSockets(); err != nil || !slices.Contains(got, sock) {
		t.Errorf("open and not known: %q %v", got, err)
	}
}
