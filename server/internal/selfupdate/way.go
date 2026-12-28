package selfupdate

import (
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"

	"acorn/internal/release"
)

const MacService = "app.acorn.server"

type Way struct {
	Can     bool   `json:"can"`
	Reason  string `json:"reason,omitempty"`
	Hint    string `json:"hint,omitempty"`
	Command string `json:"command,omitempty"`

	CanAuto      bool   `json:"canAuto"`
	AutoHint     string `json:"autoHint,omitempty"`
	AutoCommand  string `json:"autoCommand,omitempty"`
	Nightly      bool   `json:"-"`
	CanNightlies bool   `json:"canNightlies"`
	AutoBefore   bool   `json:"-"`

	Service string `json:"-"`
	User    bool   `json:"-"`
	Program string `json:"-"`
}

type around struct {
	goos, version, program string
	docker, hosted, root   bool
	cgroup                 string
	launchd                string
	mainPID                func(unit string, user bool) int
	pid                    int
	writable               func(dir string) bool
	timer                  timer
}

type timer struct {
	on  bool
	old bool
}

const installerAgain = "curl -fsSL " + release.DefaultURL + "/install.sh | sudo bash"

func findTimer(user bool) (t timer) {
	units := "/etc/systemd/system"
	if user {
		home, err := os.UserHomeDir()
		if err != nil {
			return t
		}
		units = filepath.Join(home, ".config/systemd/user")
	}
	if _, err := os.Lstat(filepath.Join(units, "timers.target.wants/acorn-update.timer")); err != nil {
		return t
	}
	b, err := os.ReadFile(filepath.Join(units, "acorn-update.service"))
	return timer{on: err == nil, old: err == nil && !strings.Contains(string(b), "--nightly")}
}

func InTimer() bool {
	b, err := os.ReadFile("/proc/self/cgroup")
	if err != nil {
		return false
	}
	unit, _ := unitOf(string(b))
	return unit == "acorn-update.service"
}

func Find(version string) Way {
	a := around{goos: runtime.GOOS, version: version, docker: os.Getenv("ACORN_IN_IMAGE") != "", hosted: os.Getenv("ACORN_HOSTED") == "1",
		root: os.Geteuid() == 0, pid: os.Getpid(), mainPID: mainPID,
		writable: func(dir string) bool { return unix.Access(dir, unix.W_OK) == nil }}
	if exe, err := os.Executable(); err == nil {
		a.program = strings.TrimSuffix(exe, " (deleted)")
		if p, err := filepath.EvalSymlinks(a.program); err == nil {
			a.program = p
		}
	}
	if b, err := os.ReadFile("/proc/self/cgroup"); err == nil {
		a.cgroup = string(b)
		_, user := unitOf(a.cgroup)
		a.timer = findTimer(user)
	}
	if os.Getppid() == 1 {
		a.launchd = os.Getenv("XPC_SERVICE_NAME")
	}
	return a.way()
}

func (a around) way() Way {
	w := a.byHand()
	switch dev := release.IsDevelopment(a.version); {
	case a.docker || dev:
	case w.Can:
		w.CanAuto = true
	case a.hosted:
		w.Nightly = a.timer.on
	case w.Service != "" && !w.User && a.timer.on:
		w.CanAuto, w.Nightly = true, true
	case w.Service != "" && !w.User:
		w.AutoHint, w.AutoCommand = "Re-run the installer on the server to enable automatic updates without changing your data.", installerAgain
	}
	w.AutoBefore = a.timer.old && (w.CanAuto || w.Nightly)
	w.CanNightlies = !a.hosted
	if !w.Can {
		w.Service, w.User, w.Program = "", false, ""
	}
	return w
}

func (a around) byHand() Way {
	w := Way{Program: a.program}
	no := func(reason, hint, command string) Way {
		w.Reason, w.Hint, w.Command = reason, hint, command
		return w
	}
	switch {
	case a.docker:
		return no("Running in Docker. Update via container image.", "Run this in your compose.yaml directory.", "docker compose pull && docker compose up -d")
	case a.hosted:
		return no("Managed server.", "Updates are handled by your host.", "")
	case release.IsDevelopment(a.version):
		return no("Development build.", "Rebuild from source to update.", "")
	}
	if a.goos == "darwin" {
		if a.launchd == MacService {
			w.Service, w.User = MacService, true
		}
	} else if unit, user := unitOf(a.cgroup); unit != "" && !(user && a.root) && a.mainPID(unit, user) == a.pid {
		w.Service, w.User = unit, user
	}
	switch {
	case w.Service == "":
		return no("Started manually. No service manager to restart it.", "Run this command, then restart Acorn.", "acorn update")
	case !w.User && !a.root:
		return no("System-wide install. Can’t update itself.", "Run this on the server. Acorn reconnects automatically.", "sudo acorn update")
	case a.program == "" || !a.writable(filepath.Dir(a.program)):
		return no("Server binary isn’t writable by this user.", "Run this on the server as the user who owns the binary.", "acorn update")
	}
	w.Can = true
	return w
}

func unitOf(cgroup string) (unit string, user bool) {
	for line := range strings.Lines(cgroup) {
		_, p, ok := strings.Cut(strings.TrimSpace(line), "::")
		if !ok {
			continue
		}
		if base := path.Base(p); strings.HasSuffix(base, ".service") && !strings.HasPrefix(base, "user@") {
			return base, strings.Contains(p, "/user@")
		}
	}
	return "", false
}

func mainPID(unit string, user bool) int {
	out, err := exec.Command("systemctl", systemctlArgs(user, "show", "--property=MainPID", "--value", unit)...).Output()
	if err != nil {
		return 0
	}
	n, _ := strconv.Atoi(strings.TrimSpace(string(out)))
	return n
}

func systemctlArgs(user bool, args ...string) []string {
	if user {
		return append([]string{"--user"}, args...)
	}
	return args
}
