package sandbox

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"acorn/internal/runtime"
)

// Net is the one way out of a sandbox without a network: a proxy of the
// server that knows which websites the bot may open (package sites).
//
// bubblewrap gives the bot a network of its own with nothing in it. The Acorn
// program stands before the command there (Bridge): it listens on 127.0.0.1
// and carries every connection to Socket. Seatbelt has no network of its own
// for a program, so its rules open Proxy and Acorn and nothing else.
type Net struct {
	Socket string // of the proxy, for bubblewrap
	Proxy  string // address of the proxy on this machine, for Seatbelt
	Acorn  string // address of the server on this machine
}

// AcornHost is what the proxy calls the server itself.
const AcornHost = "acorn:0"

// netSocket is where the socket of the proxy is in the sandbox.
const netSocket = "/run/acorn-net"

// CanLimitNet reports whether ForNet works here.
func (s *Sandbox) CanLimitNet() bool { return s.Active() && s.netErr == nil }

// NetReason says why not ("" when it does).
func (s *Sandbox) NetReason() string {
	switch {
	case !s.Active():
		return s.Reason()
	case s.netErr != nil:
		return s.netErr.Error()
	}
	return ""
}

// ForNet is For with n as the only network.
func (s *Sandbox) ForNet(botDir string, n Net) runtime.WrapFunc {
	botDir = filepath.Clean(botDir)
	return func(path string, args []string) (string, []string) {
		if s.kind == ModeSeatbelt {
			return s.seatbeltCommand(botDir, &n, path, args)
		}
		cut, err := s.netArgs(n.Socket)
		if err != nil {
			// Rather no command than one with a way out.
			s.cfg.Log.Error("sandbox: a command of a bot did not start", "bot", botDir, "err", err)
			return "/bin/sh", []string{"-c", `echo "Acorn could not limit the internet of this bot, so the command did not start." >&2; exit 126`}
		}
		a := append(s.Args(botDir), cut...)
		a = append(a, "--", s.cfg.Helper, "net-bridge", n.Acorn, path)
		return s.bwrap, append(a, args...)
	}
}

// netArgs cut the network off. A socket in the file system is a network too:
// docker.sock starts containers that have the real one. So /run is empty, and
// sockets in other places are covered.
func (s *Sandbox) netArgs(socket string) ([]string, error) {
	open, err := s.openSockets()
	if err != nil {
		return nil, err
	}
	args := []string{"--unshare-net", "--tmpfs", "/run"}
	for _, p := range []string{"/run/current-system", "/run/wrappers"} { // the programs of NixOS
		if isDir(p) {
			args = append(args, "--ro-bind", p, p)
		}
	}
	args = append(args, "--dir", fmt.Sprintf("/run/user/%d", os.Getuid()))
	for _, p := range open {
		args = append(args, "--ro-bind", "/dev/null", p)
	}
	return append(args, "--bind", socket, netSocket), nil
}

// openSockets lists the sockets of this machine that a bot would see: outside
// of the hidden folders, or in one that is shown again.
func (s *Sandbox) openSockets() ([]string, error) {
	hidden := []string{"/run", "/tmp", "/var/tmp", filepath.Clean(s.cfg.DataDir)}
	if s.home != "" {
		hidden = append(hidden, s.home)
	}
	shown := append(append(append([]string{}, s.homeShown...), s.cfg.ReadOnly...), s.cfg.ReadWrite...)
	dirs, _ := s.agentReads()
	shown = append(append(shown, dirs...), SignInDir(s.cfg.DataDir))
	in := func(p string, dirs []string) bool {
		return slices.ContainsFunc(dirs, func(d string) bool { return inside(p, d) })
	}
	list, err := os.ReadFile("/proc/net/unix")
	if err != nil {
		return nil, fmt.Errorf("the sockets of this machine are not known: %w", err)
	}
	var out []string
	for line := range strings.Lines(string(list)) {
		p, err := filepath.EvalSymlinks(socketPath(line))
		if err != nil || !filepath.IsAbs(p) || slices.Contains(out, p) || in(p, hidden) && !in(p, shown) {
			continue
		}
		if fi, err := os.Stat(p); err == nil && fi.Mode()&os.ModeSocket != 0 {
			out = append(out, p)
		}
	}
	return out, nil
}

// socketPath is the path in a line of /proc/net/unix ("" for a socket without
// one). It comes after seven columns and can have spaces in it.
func socketPath(line string) string {
	line = strings.TrimSuffix(line, "\n")
	for range 7 {
		_, rest, ok := strings.Cut(strings.TrimLeft(line, " "), " ")
		if !ok {
			return ""
		}
		line = rest
	}
	return line
}

// probeNet sees whether a network of its own works: some containers forbid it.
func probeNet(s *Sandbox) error {
	if s.cfg.Helper == "" {
		return errors.New("the acorn program for the sandbox is missing")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	args := append(s.baseArgs(), "--unshare-net", "--tmpfs", "/run", "--", "/bin/true")
	if out, err := exec.CommandContext(ctx, s.bwrap, args...).CombinedOutput(); err != nil {
		return fmt.Errorf("bubblewrap cannot give a bot a network of its own here: %v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// proxyEnv tells programs where the proxy is. Most read one of the first four;
// Node.js needs the last one.
func proxyEnv(addr string) []string {
	url, local := "http://"+addr, "localhost,127.0.0.1,::1"
	return []string{"HTTP_PROXY=" + url, "HTTPS_PROXY=" + url, "http_proxy=" + url, "https_proxy=" + url,
		"NO_PROXY=" + local, "no_proxy=" + local, "NODE_USE_ENV_PROXY=1"}
}

// Bridge is "acorn net-bridge <acorn> <command> …", the first program in a
// sandbox without a network. It opens the two addresses, hands them to a
// process beside it (BridgeServe) and becomes the command.
func Bridge(args []string) error {
	if len(args) < 2 {
		return errors.New("net-bridge needs the address of the server and a command")
	}
	path, err := exec.LookPath(args[1])
	if err != nil {
		return err
	}
	null, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	files := []*os.File{null, null, null}
	proxy := ""
	for _, addr := range []string{"127.0.0.1:0", args[0]} {
		l, err := net.Listen("tcp", addr)
		if err != nil {
			return err
		}
		f, err := l.(*net.TCPListener).File()
		if err != nil {
			return err
		}
		if proxy == "" {
			proxy = l.Addr().String()
		}
		files = append(files, f)
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	// In a session of its own: what ends the command's group must not end it.
	// It goes with the sandbox, when the command ends.
	if _, err := os.StartProcess(exe, []string{"acorn", "net-serve"}, &os.ProcAttr{Files: files, Env: []string{}, Sys: &syscall.SysProcAttr{Setsid: true}}); err != nil {
		return err
	}
	for _, kv := range proxyEnv(proxy) {
		k, v, _ := strings.Cut(kv, "=")
		if err := os.Setenv(k, v); err != nil {
			return err
		}
	}
	return syscall.Exec(path, args[1:], os.Environ())
}

// BridgeServe is "acorn net-serve": file 3 is the listener for the proxy, 4
// the one that stands for the server.
func BridgeServe() error {
	errs := make(chan error, 2)
	for i, target := range []string{"", AcornHost} {
		l, err := net.FileListener(os.NewFile(uintptr(3+i), "listener"))
		if err != nil {
			return err
		}
		go func() {
			for {
				c, err := l.Accept()
				if err != nil {
					errs <- err
					return
				}
				go carry(c.(*net.TCPConn), target)
			}
		}()
	}
	return <-errs
}

func carry(in *net.TCPConn, target string) {
	defer in.Close()
	c, err := net.DialTimeout("unix", netSocket, 10*time.Second)
	if err != nil {
		return
	}
	out := c.(*net.UnixConn)
	defer out.Close()
	from := io.Reader(out)
	if target != "" {
		if _, err := fmt.Fprintf(out, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", target, target); err != nil {
			return
		}
		r := bufio.NewReader(out)
		res, err := http.ReadResponse(r, &http.Request{Method: http.MethodConnect})
		if err != nil || res.StatusCode != http.StatusOK {
			return
		}
		from = r
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		if _, err := io.Copy(out, in); err != nil {
			_ = out.Close()
			return
		}
		_ = out.CloseWrite()
	}()
	if _, err := io.Copy(in, from); err != nil {
		_ = in.Close()
	} else {
		_ = in.CloseWrite()
	}
	<-done
}
