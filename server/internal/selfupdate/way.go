// Package selfupdate lets the app update the server it talks to. The work is
// done by "acorn update" in a process of its own, so that it lives on while
// the server is replaced and started again.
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

// MacService is the launchd service of the installer.
const MacService = "app.acorn.server"

// Way says how this server can be updated.
type Way struct {
	// Can: the server may replace its program, and something starts it again.
	Can bool `json:"can"`
	// Else: why not, and what to do instead.
	Reason  string `json:"reason,omitempty"`
	Hint    string `json:"hint,omitempty"`
	Command string `json:"command,omitempty"`

	// CanAuto: it can also happen at night, without being asked. When only that
	// is missing, AutoHint and AutoCommand say how to get it.
	CanAuto     bool   `json:"canAuto"`
	AutoHint    string `json:"autoHint,omitempty"`
	AutoCommand string `json:"autoCommand,omitempty"`
	// Nightly: a timer of root does it, when the server says so. (Nothing to do
	// with nightly versions.)
	Nightly bool `json:"-"`
	// CanNightlies: the user may choose nightly versions.
	CanNightlies bool `json:"canNightlies"`
	// AutoBefore: it was chosen at the installation, before the app could.
	AutoBefore bool `json:"-"`

	// Service is what runs this server; User: it belongs to the user's own
	// service manager.
	Service string `json:"-"`
	User    bool   `json:"-"`
	// Program is the file to replace.
	Program string `json:"-"`
}

// around is what a Way depends on; tests make their own.
type around struct {
	goos, version, program string
	docker, hosted, root   bool
	cgroup                 string // Linux: /proc/self/cgroup
	launchd                string // macOS: XPC_SERVICE_NAME of a program that launchd started
	mainPID                func(unit string, user bool) int
	pid                    int
	writable               func(dir string) bool
	timer                  timer
}

// timer is the nightly timer of the installer (Linux).
type timer struct {
	on bool
	// old: from before the app had a switch. It was only there for a user
	// who had chosen nightly updates.
	old bool
}

// installerAgain adds the timer to a server that has none.
const installerAgain = "curl -fsSL " + release.DefaultURL + "/install.sh | sudo bash"

// findTimer looks for the timer beside the unit of the server.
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

// InTimer: the installer's nightly timer started this process. Timers from
// before the app had a switch run a plain "acorn update".
func InTimer() bool {
	b, err := os.ReadFile("/proc/self/cgroup")
	if err != nil {
		return false
	}
	unit, _ := unitOf(string(b))
	return unit == "acorn-update.service"
}

// Find looks at how this process runs.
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
	case a.hosted: // the choice of whoever runs it, not of the user
		w.Nightly = a.timer.on
	case w.Service != "" && !w.User && a.timer.on:
		w.CanAuto, w.Nightly = true, true
	case w.Service != "" && !w.User:
		w.AutoHint, w.AutoCommand = "Run the installer on the server once more. It adds what nightly updates need, and keeps everything else.", installerAgain
	}
	w.AutoBefore = a.timer.old && (w.CanAuto || w.Nightly)
	// Also where the server is updated by hand: the apps follow the choice.
	w.CanNightlies = !a.hosted
	if !w.Can {
		w.Service, w.User, w.Program = "", false, "" // nothing here is to be replaced
	}
	return w
}

// byHand says whether somebody can start an update from the app.
func (a around) byHand() Way {
	w := Way{Program: a.program}
	no := func(reason, hint, command string) Way {
		w.Reason, w.Hint, w.Command = reason, hint, command
		return w
	}
	switch {
	case a.docker:
		return no("This server runs in Docker, where the image is updated.", "Run the command next to compose.yaml.", "docker compose pull && docker compose up -d")
	case a.hosted:
		return no("Somebody runs this server for you.", "They install new versions.", "")
	case release.IsDevelopment(a.version):
		return no("This server is a development build.", "Build it again from its source.", "")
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
		return no("This server was started by hand, so nothing would start it again.", "Run the command, then start Acorn again.", "acorn update")
	case !w.User && !a.root:
		return no("This server was installed for the whole machine, so it may not change its own program.", "Run the command on the server. The app comes back by itself.", "sudo acorn update")
	case a.program == "" || !a.writable(filepath.Dir(a.program)):
		return no("This server may not change its own program.", "Run the command on the server, as the user who owns the program.", "acorn update")
	}
	w.Can = true
	return w
}

// unitOf reads the systemd service out of /proc/self/cgroup, for example
// "0::/user.slice/user-1000.slice/user@1000.service/app.slice/acorn.service".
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

// mainPID makes sure that the service is this server, and not something that
// started it by the way.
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
