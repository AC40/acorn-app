package tailscale

import (
	"os"
	"os/exec"
	"runtime"
)

const macApp = "/Applications/Tailscale.app/Contents/MacOS/Tailscale"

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
