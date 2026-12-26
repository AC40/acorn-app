package sandbox

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"acorn/internal/files"
)

// Seatbelt is the sandbox of macOS, used through sandbox-exec like Codex CLI
// and Claude Code do. The profile closes everything and opens what a shell,
// Node, git and the agents need. The promise is the one of bubblewrap: a bot
// reads the system and the programs, but no home folder and nothing of the
// data folder except its own part, and writes only there.
//
// Two things differ, because Seatbelt can only allow or refuse a path and
// not put another folder in its place:
//
//   - /tmp and the user's temporary folder are closed. A bot has a folder of
//     its own in there (TMPDIR; macOS itself puts it where
//     DIRHELPER_USER_DIR_SUFFIX says, for programs that ask the system).
//   - The keychain is closed. The one item Claude Code needs goes through the
//     server (keychain.go).
//
// One gap stays, and docs/SAFETY.md says so: a program can ask the kernel for
// the arguments and the environment of the other programs of the same user
// (sysctl kern.procargs2). No rule of Seatbelt stops that, not even "deny
// default" (tried on macOS 26.7). Programs of macOS itself keep their
// environment to themselves, all others do not.
const sandboxExec = "/usr/bin/sandbox-exec"

// seatbeltBase follows the profiles of Codex CLI
// (codex-rs/sandboxing/src/seatbelt_base_policy.sbpl, Apache-2.0) and of
// Anthropic's sandbox-runtime (macos-sandbox-utils.ts, Apache-2.0).
//
// Left out on purpose, each a way out: com.apple.SecurityServer and
// com.apple.securityd.xpc (keychain), launchservicesd and lsopen ("open"
// starts programs outside the sandbox), appleevents (steers other apps),
// pasteboard, windowserver and tccd (clipboard, screen), and job-creation
// (launchd).
const seatbeltBase = `(version 1)
(deny default)

(allow process-exec)
(allow process-fork)
(allow signal (target same-sandbox))
(allow process-info* (target same-sandbox))
(allow mach-priv-task-port (target same-sandbox))
(allow user-preference-read)

(allow mach-lookup
  (global-name "com.apple.bsd.dirhelper")
  (global-name "com.apple.logd")
  (global-name "com.apple.system.logger")
  (global-name "com.apple.system.notification_center")
  (global-name "com.apple.system.opendirectoryd.libinfo")
  (global-name "com.apple.system.opendirectoryd.membership")
  (global-name "com.apple.system.DirectoryService.libinfo_v1")
  (global-name "com.apple.PowerManagement.control"))

(allow ipc-posix-sem)
(allow ipc-posix-shm-read* (ipc-posix-name "apple.shm.notification_center"))
(allow ipc-posix-shm-read-data ipc-posix-shm-write-create ipc-posix-shm-write-unlink
  (ipc-posix-name-regex #"^/__KMP_REGISTERED_LIB_[0-9]+$"))
(allow iokit-open (iokit-registry-entry-class "RootDomainUserClient"))
(allow iokit-get-properties)
(allow system-socket (require-all (socket-domain AF_SYSTEM) (socket-protocol 2)))

(allow sysctl-read
  (sysctl-name-prefix "hw.")
  (sysctl-name-prefix "machdep.cpu.")
  (sysctl-name "machdep.ptrauth_enabled")
  (sysctl-name "kern.argmax")
  (sysctl-name "kern.bootargs")
  (sysctl-name "kern.boottime")
  (sysctl-name "kern.clockrate")
  (sysctl-name "kern.hostname")
  (sysctl-name "kern.iossupportversion")
  (sysctl-name "kern.maxfiles")
  (sysctl-name "kern.maxfilesperproc")
  (sysctl-name "kern.maxproc")
  (sysctl-name "kern.maxprocperuid")
  (sysctl-name "kern.ngroups")
  (sysctl-name "kern.osproductversion")
  (sysctl-name "kern.osrelease")
  (sysctl-name "kern.osrevision")
  (sysctl-name "kern.ostype")
  (sysctl-name "kern.osvariant_status")
  (sysctl-name "kern.osversion")
  (sysctl-name "kern.secure_kernel")
  (sysctl-name "kern.sysv.semmns")
  (sysctl-name "kern.tcsm_available")
  (sysctl-name "kern.tcsm_enable")
  (sysctl-name "kern.usrstack64")
  (sysctl-name "kern.version")
  (sysctl-name "kern.willshutdown")
  (sysctl-name "security.mac.lockdown_mode_state")
  (sysctl-name "sysctl.proc_cputype")
  (sysctl-name "vm.loadavg")
  (sysctl-name "vm.swapusage")
  (sysctl-name-prefix "kern.proc.pgrp.")
  (sysctl-name-prefix "kern.proc.pid.")
  (sysctl-name-prefix "net.routetable"))
(allow sysctl-write (sysctl-name "kern.tcsm_enable") (sysctl-name "kern.grade_cputype"))

(allow pseudo-tty)
(allow file-read* file-write* file-ioctl (literal "/dev/ptmx"))
(allow file-read* file-write* (require-all (regex #"^/dev/ttys[0-9]+") (extension "com.apple.sandbox.pty")))
(allow file-ioctl (regex #"^/dev/ttys[0-9]+"))
(allow file-read* file-write-data file-ioctl
  (literal "/dev/null") (literal "/dev/zero") (literal "/dev/dtracehelper") (literal "/dev/tty"))
(allow file-write-data file-read-data (subpath "/dev/fd"))
(allow file-read* file-ioctl (literal "/dev/random") (literal "/dev/urandom"))
`

// seatbeltClosed are the places outside the system that hold what belongs to
// people: other disks (also backups of homes), temporary files and the
// system logs. The homes, the data folder and the hidden home come on top.
//
// Reading starts from "everything" like in bubblewrap, where the system is
// one read-only mount.
var seatbeltClosed = []string{"/Volumes", "/private/tmp", "/private/var/tmp", "/private/var/folders",
	"/private/var/log", "/Library/Logs", "/private/var/db/diagnostics", "/private/var/db/uuidtext", "/private/var/at", "/private/var/mail",
	"/private/var/root", "/Library/Caches", "/cores", "/.vol", "/System/Volumes/Data/.Spotlight-V100"}

const seatbeltNetwork = `
(allow network-outbound (remote ip))
(allow network-inbound (local ip))
(allow network-bind (local ip))
(allow network-outbound (literal "/private/var/run/mDNSResponder"))
(allow mach-lookup
  (global-name "com.apple.SystemConfiguration.DNSConfiguration")
  (global-name "com.apple.SystemConfiguration.configd")
  (global-name "com.apple.networkd")
  (global-name "com.apple.ocspd")
  (global-name "com.apple.trustd")
  (global-name "com.apple.trustd.agent"))
`

// seatbeltLimited is what a bot with limited internet gets in its place: the
// ports of its proxy and of the server. Its programs can still listen, but
// they do not reach each other: a rule cannot tell a port of the bot from one
// of the machine. Names are not looked up, and trustd stays closed too,
// because it opens addresses that stand in a certificate.
func seatbeltLimited(n Net) string {
	port := func(addr string) string { return addr[strings.LastIndex(addr, ":")+1:] }
	return `
(allow network-outbound (remote ip "localhost:` + port(n.Proxy) + `") (remote ip "localhost:` + port(n.Acorn) + `"))
(allow network-inbound (local ip "localhost:*"))
(allow network-bind (local ip "localhost:*"))
`
}

// profile collects rules; paths travel as parameters, so no name of a folder
// can end up as a rule.
type profile struct {
	b      strings.Builder
	params []string
}

func (p *profile) param(path string) string {
	name := "P" + strconv.Itoa(len(p.params))
	p.params = append(p.params, "-D"+name+"="+path)
	return `(param "` + name + `")`
}

func (p *profile) rule(what, filter string, paths []string) {
	if len(paths) == 0 {
		return
	}
	p.b.WriteString("(" + what)
	for _, path := range paths {
		p.b.WriteString(" (" + filter + " " + p.param(path) + ")")
	}
	p.b.WriteString(")\n")
}

// realPath is what the kernel calls a path: Seatbelt compares without links.
// What does not exist yet keeps its name below the part that does.
func realPath(p string) string {
	p = filepath.Clean(p)
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	if dir := filepath.Dir(p); dir != p {
		return filepath.Join(realPath(dir), filepath.Base(p))
	}
	return p
}

func realPaths(in []string) []string {
	out := make([]string, 0, len(in))
	for _, p := range in {
		if p != "" {
			out = append(out, realPath(p))
		}
	}
	return out
}

// above lists the folders on the way to paths. Programs look at each of them
// (realpath, getcwd); they learn that they exist and no more.
func above(paths []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, p := range paths {
		for d := filepath.Dir(p); d != "/" && !seen[d]; d = filepath.Dir(d) {
			seen[d] = true
			out = append(out, d)
		}
	}
	return out
}

// seatbeltArgs returns the arguments of sandbox-exec for a bot, without the
// command. n is the only network when it is not nil.
func (s *Sandbox) seatbeltArgs(botDir string, n *Net) []string {
	p := &profile{}
	p.b.WriteString(seatbeltBase)

	closed := slices.Clone(seatbeltClosed)
	if !s.cfg.ShowHome {
		closed = append(closed, "/Users")
	}
	if s.home != "" {
		closed = append(closed, realPath(s.home))
	}
	closed = append(append(closed, realPath(s.cfg.DataDir)), s.shownAgentDirs()...)

	own, _ := s.ownParts(botDir)
	write := realPaths(append(own, s.cfg.ReadWrite...))
	write = append(write, s.tempDirs(botDir)...)
	read := realPaths(append(append([]string{}, s.homeShown...), s.cfg.ReadOnly...))
	readDirs, readFiles := s.agentReads()
	read = append(read, readDirs...)
	if s.cfg.AgentHome != "" {
		write = append(write, realPath(SignInDir(s.cfg.DataDir)))
	}

	p.b.WriteString("\n(allow file-read* file-test-existence file-map-executable)\n")
	p.rule("deny file-read* file-test-existence file-map-executable", "subpath", closed)
	// A tool folder that is a link: the link itself must be readable too.
	for _, l := range s.homeShown {
		if r := realPath(l); r != filepath.Join(realPath(filepath.Dir(l)), filepath.Base(l)) {
			readFiles = append(readFiles, filepath.Join(realPath(filepath.Dir(l)), filepath.Base(l)))
		}
	}
	open := append(append(append([]string{}, write...), read...), readFiles...)
	p.rule("allow file-read-metadata file-test-existence", "literal", above(open))
	p.rule("allow file-read* file-test-existence file-map-executable", "subpath", append(append([]string{}, write...), read...))
	p.rule("allow file-write*", "subpath", write)
	// But not these folders themselves: a bot could move one away and leave a
	// link in its place, which the server then follows.
	p.rule("deny file-write-unlink", "literal", write)
	p.rule("allow file-read* file-test-existence", "literal", readFiles)
	if len(s.userTemp) > 0 {
		// Where macOS notes the place of its developer tools. Not for writing:
		// the user's own "git" goes where this file says.
		p.rule("allow file-read* file-test-existence", "literal", []string{filepath.Join(s.userTemp[0], "xcrun_db")})
	}

	if n == nil {
		p.b.WriteString(seatbeltNetwork)
	} else {
		p.b.WriteString(seatbeltLimited(*n))
	}
	p.b.WriteString("(allow system-socket (socket-domain AF_UNIX))\n")
	// Sockets of others stay closed: docker.sock or an ssh-agent is a way out.
	p.rule("allow network-bind network-outbound network-inbound", "subpath", write)
	if s.cfg.AgentHome != "" {
		sock := []string{realPath(KeychainSocket(s.cfg.DataDir))}
		p.rule("allow network-outbound", "literal", sock)
		p.rule("allow file-read* file-test-existence file-write-data", "literal", sock)
	}
	return append([]string{"-p", p.b.String()}, p.params...)
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// seatbeltShell sets what the profile makes necessary and then becomes the
// command. $1 is the bot's temporary folder, $2 the folder with the helpers,
// $3 the socket of the keychain, $4 the programs of Xcode or its command line
// tools. Those stand before /usr/bin, whose "git" and "python3" only look for
// them there, over a second each time when they cannot store what they found.
const seatbeltShell = `export TMPDIR="$1/" TMP="$1" TEMP="$1" TMPPREFIX="$1/zsh" CLAUDE_CODE_TMPDIR="$1" HOMEBREW_TEMP="$1" ` +
	`DIRHELPER_USER_DIR_SUFFIX="${1##*/}" HOMEBREW_NO_AUTO_UPDATE=1 ACORN_KEYCHAIN="$3" ` +
	// Codex reads the certificates from the keychain otherwise.
	`SSL_CERT_FILE="${SSL_CERT_FILE:-/etc/ssl/cert.pem}"
p=":$PATH:"; [ -z "$4" ] || p="${p/:\/usr\/bin:/:$4:/usr/bin:}"; p="${p%:}"; export PATH="$2$p"
shift 4; exec "$@"`

func (s *Sandbox) seatbeltCommand(botDir string, n *Net, path string, args []string) (string, []string) {
	s.prepareSeatbelt(botDir)
	a := s.seatbeltArgs(botDir, n)
	if n != nil {
		a = append(append(a, "/usr/bin/env"), proxyEnv(n.Proxy)...)
	}
	a = append(a, "/bin/bash", "-c", seatbeltShell, "acorn", s.tempDirs(botDir)[0],
		HelpersDir(s.cfg.DataDir), KeychainSocket(s.cfg.DataDir), s.devBin, path)
	return sandboxExec, append(a, args...)
}

// developerBin is where macOS keeps git, python3 and the like ("" when none of
// it is installed).
func developerBin() string {
	b, err := exec.Command("/usr/bin/xcode-select", "-p").Output()
	if dir := filepath.Join(strings.TrimSpace(string(b)), "usr", "bin"); err == nil && filepath.IsAbs(dir) && isDir(dir) {
		return dir
	}
	return ""
}

// HelpersDir holds programs that stand in for those of macOS in the sandbox.
func HelpersDir(dataDir string) string { return filepath.Join(dataDir, "bin", "mac") }

// mktempHelper: the one of macOS makes its files in the temporary folder of
// the user, whatever TMPDIR says, unless it gets a whole path.
const mktempHelper = `#!/bin/sh
f=; t=tmp; d="${TMPDIR%/}"
while getopts dqup:t: o; do case $o in d|q|u) f="$f -$o" ;; t) t="$OPTARG" ;; p) d="$OPTARG" ;; *) exec /usr/bin/mktemp "$@" ;; esac; done
[ $# -lt $OPTIND ] || exec /usr/bin/mktemp "$@"
exec /usr/bin/mktemp $f "$d/$t.XXXXXXXXXX"
`

// writeHelpers puts them there. acornBin answers as "security".
func writeHelpers(dataDir, acornBin string) error {
	dir := HelpersDir(dataDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	link := filepath.Join(dir, "security")
	if cur, err := os.Readlink(link); err != nil || cur != acornBin {
		_ = os.Remove(link)
		if err := os.Symlink(acornBin, link); err != nil {
			return err
		}
	}
	return os.WriteFile(filepath.Join(dir, "mktemp"), []byte(mktempHelper), 0o755)
}

// tempDirs are the bot's own temporary and cache folder in those of the user.
func (s *Sandbox) tempDirs(botDir string) []string {
	sum := sha256.Sum256([]byte(realPath(botDir)))
	name := "acorn-" + hex.EncodeToString(sum[:6])
	out := make([]string, 0, 2)
	for _, d := range s.userTemp {
		out = append(out, filepath.Join(d, name))
	}
	return out
}

// userTempDirs asks macOS for the user's temporary and cache folder.
func userTempDirs() []string {
	var out []string
	for _, name := range []string{"DARWIN_USER_TEMP_DIR", "DARWIN_USER_CACHE_DIR"} {
		b, err := exec.Command("/usr/bin/getconf", name).Output()
		if d := strings.TrimSpace(string(b)); err == nil && filepath.IsAbs(d) {
			out = append(out, realPath(d))
		}
	}
	if len(out) == 0 {
		out = append(out, realPath(os.TempDir()))
	}
	return out
}

// prepareSeatbelt makes the bot's temporary folders and its agent folders.
func (s *Sandbox) prepareSeatbelt(botDir string) {
	s.emptyTemp(botDir)
	for _, d := range s.tempDirs(botDir) {
		if err := os.MkdirAll(d, 0o700); err != nil {
			s.cfg.Log.Warn("sandbox: make the bot's temporary folder", "folder", d, "err", err)
		}
	}
	s.prepareAgents(botDir)
}

// emptyTemp empties the temporary folders of a new bot: what lies there is from
// a deleted bot that had the same handle. The folder for its agent folders
// tells a new bot from one that runs, so it is made here, also when the user
// has no agent program. Two processes of a new bot can start at the same time.
func (s *Sandbox) emptyTemp(botDir string) {
	s.newBot.Lock()
	defer s.newBot.Unlock()
	own := filepath.Join(botDir, OwnAgents)
	if _, err := os.Lstat(own); !errors.Is(err, fs.ErrNotExist) {
		return
	}
	for _, d := range s.tempDirs(botDir) {
		if err := files.RemoveTree(d); err != nil {
			s.cfg.Log.Error("sandbox: empty the temporary folder for a new bot", "folder", d, "err", err)
		}
	}
	if err := os.MkdirAll(own, 0o700); err != nil {
		s.cfg.Log.Error("sandbox: make the folder for the bot's agent folders", "bot", botDir, "err", err)
	}
}

// probeSeatbelt runs a trivial command in the sandbox.
func probeSeatbelt(s *Sandbox) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	// No bot has this name; nothing is made.
	args := append(s.seatbeltArgs(filepath.Join(s.cfg.DataDir, "bots", ".probe"), nil), "/usr/bin/true")
	if out, err := exec.CommandContext(ctx, sandboxExec, args...).CombinedOutput(); err != nil {
		msg := strings.TrimSpace(string(out))
		if strings.Contains(msg, "sandbox_apply") {
			msg += " (Acorn itself seems to run in a sandbox; macOS does not allow one inside another)"
		}
		return fmt.Errorf("Seatbelt (sandbox-exec) does not work here: %v: %s", err, msg)
	}
	return nil
}
