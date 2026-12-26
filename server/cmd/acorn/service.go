package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"time"
)

type serviceKind int

const (
	noService     serviceKind = iota
	systemService             // systemd, for the whole machine
	userService               // systemd, for one user
	launchAgent               // launchd on a Mac, for one user
)

// service is how the installer made the server start by itself.
type service struct {
	kind serviceKind
	unit string // the name of the service, for a launchAgent its file
}

// findService looks for the service of a data folder. Ask before
// becomeOwner: root has the service of the system, its owner none.
func findService(data string) service {
	home, _ := os.UserHomeDir()
	there := func(file string) bool { _, err := os.Stat(file); return err == nil }
	if runtime.GOOS == "darwin" {
		if unit := filepath.Join(home, "Library/LaunchAgents/app.acorn.server.plist"); there(unit) {
			return service{launchAgent, unit}
		}
		return service{}
	}
	if (os.Geteuid() == 0 || data == systemData) && there("/etc/systemd/system/acorn.service") {
		return service{systemService, "acorn"}
	}
	if os.Geteuid() != 0 && there(filepath.Join(home, ".config/systemd/user/acorn.service")) {
		return service{userService, "acorn"}
	}
	return service{}
}

// namedService is the service that the running server says it is.
func namedService(name string) service {
	switch {
	case runtime.GOOS == "darwin":
		return findService("") // there is only the one of the installer
	case os.Geteuid() == 0:
		return service{systemService, name}
	}
	return service{userService, name}
}

func (s service) stop() error {
	switch s.kind {
	case systemService:
		return run(exec.Command("systemctl", "stop", s.unit))
	case userService:
		return run(exec.Command("systemctl", "--user", "stop", s.unit))
	case launchAgent:
		err := run(exec.Command("launchctl", "bootout", launchTarget()))
		if run(exec.Command("launchctl", "print", launchTarget())) != nil {
			return nil // it is gone, or was not there
		}
		return err
	}
	return nil
}

func (s service) start() (err error) {
	switch s.kind {
	case systemService:
		return run(exec.Command("systemctl", "start", s.unit))
	case userService:
		return run(exec.Command("systemctl", "--user", "start", s.unit))
	case launchAgent:
		for range 10 { // launchd says no while the old one still ends
			if err = run(exec.Command("launchctl", "bootstrap", launchDomain(), s.unit)); err == nil {
				return nil
			}
			time.Sleep(time.Second)
		}
	}
	return err
}

// restartHint is the command for the user.
func (s service) restartHint() string {
	switch s.kind {
	case systemService:
		return "sudo systemctl restart " + s.unit
	case userService:
		return "systemctl --user restart " + s.unit
	case launchAgent:
		return "launchctl kickstart -k " + launchTarget()
	}
	return "acorn serve"
}

func launchDomain() string { return "gui/" + strconv.Itoa(os.Getuid()) }

func launchTarget() string { return launchDomain() + "/app.acorn.server" }
