// Package tailscale finds the command of Tailscale on this machine.
package tailscale

import (
	"os"
	"os/exec"
	"runtime"
)

// macApp is the command inside the Mac app, which puts none into the path.
const macApp = "/Applications/Tailscale.app/Contents/MacOS/Tailscale"

// Program is the path of the command, or "" without Tailscale.
func Program() string {
	if p, err := exec.LookPath("tailscale"); err == nil {
		return p
	}
	if runtime.GOOS == "darwin" {
		if _, err := os.Stat(macApp); err == nil {
			return macApp
		}
	}
	return ""
}
