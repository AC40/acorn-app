package doctor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"acorn/internal/backup"
)

// Checks of the machine and the data folder. They need no running server.

// DataDir: the folder is there and can be written.
func DataDir(dir string) Probe {
	return Probe{"data", "Data folder", func(context.Context) Check {
		fi, err := os.Stat(dir)
		switch {
		case err != nil:
			return Check{State: Fail, Message: dir + " does not exist", Hint: "Set Acorn up first.", Command: "acorn setup"}
		case !fi.IsDir():
			return Check{State: Fail, Message: dir + " is not a folder", Hint: "Move it away, then set Acorn up."}
		}
		f, err := os.CreateTemp(dir, ".doctor-*")
		if err != nil {
			return Check{State: Fail, Message: dir + " cannot be written", Hint: "Check the owner and the permissions of the folder, and whether the disk is full.", Command: "ls -ld " + quote(dir)}
		}
		f.Close()
		os.Remove(f.Name())
		return Check{State: OK, Message: dir}
	}}
}

// MasterKey: the key of the vault is there, opens, and is closed to others.
// load tries it; file is where it lies, "" when it comes from outside.
func MasterKey(file string, load func() error) Probe {
	return Probe{"key", "Key of the vault", func(context.Context) Check {
		if file == "" {
			if err := load(); err != nil {
				return Check{State: Fail, Message: err.Error(), Hint: "Check ACORN_MASTER_KEY in the settings of the service."}
			}
			return Check{State: OK, Message: "from ACORN_MASTER_KEY"}
		}
		fi, err := os.Stat(file)
		if err != nil {
			return Check{State: Fail, Message: "The key is missing", Hint: "Without it nobody can open the saved secrets. Bring the file back from a backup. On a new server, set Acorn up.", Command: "acorn setup"}
		}
		if err := load(); err != nil {
			return Check{State: Fail, Message: err.Error(), Hint: "Bring the key back from a backup."}
		}
		if fi.Mode().Perm()&0o077 != 0 {
			return Check{State: Warn, Message: "Other users of this machine can read the key", Hint: "Only Acorn should read it.",
				Command: "chmod 600 " + quote(file), fix: func() error { return os.Chmod(file, 0o600) }}
		}
		return Check{State: OK, Message: "there, and closed to others"}
	}}
}

// Tool: a program that Acorn starts is there and runs.
func Tool(name, why, hint string) Probe {
	return Probe{name, name, func(ctx context.Context) Check {
		p, err := exec.LookPath(name)
		if err != nil {
			return Check{State: Warn, Message: "not found. " + why, Hint: hint}
		}
		out, err := exec.CommandContext(ctx, p, "--version").Output()
		if err != nil {
			return Check{State: Warn, Message: p + " does not run: " + err.Error(), Hint: hint}
		}
		return Check{State: OK, Message: strings.TrimSpace(string(out)) + " (" + p + ")"}
	}}
}

// minNode is the oldest Node.js that the agents run with.
const minNode = 22

// Node: Node.js is there and new enough.
func Node() Probe {
	hint := fmt.Sprintf("Install Node.js %d or newer: https://nodejs.org", minNode)
	p := Tool("node", "Most agents need Node.js.", hint)
	run := p.Run
	p.Run = func(ctx context.Context) Check {
		c := run(ctx)
		major, _, _ := strings.Cut(strings.TrimPrefix(c.Message, "v"), ".")
		if n, err := strconv.Atoi(major); c.State == OK && err == nil && n < minNode {
			c = Check{State: Fail, Message: c.Message + " is too old for the agents", Hint: hint}
		}
		return c
	}
	return p
}

// Tools are the programs that agents need.
func Tools() []Probe {
	return []Probe{
		Node(),
		Tool("npm", "Acorn installs agents with it.", "It comes with Node.js."),
		Tool("npx", "It starts agents and MCP servers.", "It comes with Node.js."),
	}
}

// Disk: there is room.
func Disk(dir string) Probe {
	return Probe{"disk", "Disk", func(context.Context) Check {
		d, err := backup.ReadDisk(dir)
		if err != nil {
			return Check{State: Warn, Message: "The free space is not known"}
		}
		c := Check{State: OK, Message: fmt.Sprintf("%.1f GB of %.0f GB is free", float64(d.Free)/(1<<30), float64(d.Total)/(1<<30))}
		if d.Level != backup.DiskOK {
			c.State = Warn
			if d.Level == backup.DiskCritical {
				c.State = Fail
			}
			c.Hint, c.Page = "Bots, agents and backups need room. Delete old backups and files, or make the disk larger.", PageStorage
		}
		return c
	}}
}

// Port: it is free, or Acorn answers there.
func Port(addr string) Probe {
	return Probe{"port", "Port", func(context.Context) Check {
		if ln, err := net.Listen("tcp", addr); err == nil {
			ln.Close()
			return Check{State: OK, Message: addr + " is free"}
		} else if errors.Is(err, os.ErrPermission) {
			return Check{State: Fail, Message: "This user may not listen on " + addr, Hint: "Ports below 1024 belong to root. Choose another one, like :7777."}
		}
		if info, err := AskServer(addr); err == nil {
			return Check{State: OK, Message: fmt.Sprintf("Acorn %s (%s) is running on %s", info.Version, info.Name, addr)}
		}
		return Check{State: Fail, Message: addr + " is used by another program", Hint: "Stop that program, or start Acorn with --addr :7778"}
	}}
}

// ServerInfo is how a server introduces itself.
type ServerInfo struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	// Nightlies: its user wants nightly versions, too.
	Nightlies bool `json:"nightlies"`
}

// AskServer asks the Acorn that listens on this machine who it is.
func AskServer(addr string) (ServerInfo, error) {
	var info ServerInfo
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return info, err
	}
	if ip := net.ParseIP(host); host == "" || ip != nil && ip.IsUnspecified() {
		host = "127.0.0.1"
	}
	client := http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get("http://" + net.JoinHostPort(host, port) + "/api/info")
	if err != nil {
		return info, errors.New("it does not answer")
	}
	defer resp.Body.Close()
	if json.NewDecoder(resp.Body).Decode(&info) != nil || info.Version == "" {
		return info, errors.New("something else answers")
	}
	return info, nil
}

// quote makes a path safe to paste into a shell.
func quote(p string) string {
	if strings.IndexFunc(p, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("/._-", r))
	}) < 0 {
		return filepath.Clean(p)
	}
	return "'" + strings.ReplaceAll(p, "'", `'\''`) + "'"
}
