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

func DataDir(dir string) Probe {
	return Probe{"data", "Data folder", func(context.Context) Check {
		fi, err := os.Stat(dir)
		switch {
		case err != nil:
			return Check{State: Fail, Message: dir + " does not exist", Hint: "Run acorn setup first.", Command: "acorn setup"}
		case !fi.IsDir():
			return Check{State: Fail, Message: dir + " is not a folder", Hint: "Move or remove it, then run acorn setup."}
		}
		f, err := os.CreateTemp(dir, ".doctor-*")
		if err != nil {
			return Check{State: Fail, Message: dir + " is not writable", Hint: "Check folder ownership, permissions, and free disk space.", Command: "ls -ld " + quote(dir)}
		}
		f.Close()
		os.Remove(f.Name())
		return Check{State: OK, Message: dir}
	}}
}

func MasterKey(file string, load func() error) Probe {
	return Probe{"key", "Vault key", func(context.Context) Check {
		if file == "" {
			if err := load(); err != nil {
				return Check{State: Fail, Message: err.Error(), Hint: "Check ACORN_MASTER_KEY in your service configuration."}
			}
			return Check{State: OK, Message: "from ACORN_MASTER_KEY"}
		}
		fi, err := os.Stat(file)
		if err != nil {
			return Check{State: Fail, Message: "Vault key missing", Hint: "Saved secrets can’t be decrypted without it. Restore it from a backup, or run acorn setup on a new server.", Command: "acorn setup"}
		}
		if err := load(); err != nil {
			return Check{State: Fail, Message: err.Error(), Hint: "Restore the vault key from a backup."}
		}
		if fi.Mode().Perm()&0o077 != 0 {
			return Check{State: Warn, Message: "Key file is readable by other users", Hint: "Restrict permissions to the Acorn user only.",
				Command: "chmod 600 " + quote(file), fix: func() error { return os.Chmod(file, 0o600) }}
		}
		return Check{State: OK, Message: "Present and private"}
	}}
}

func Tool(name, why, hint string) Probe {
	return Probe{name, name, func(ctx context.Context) Check {
		p, err := exec.LookPath(name)
		if err != nil {
			return Check{State: Warn, Message: "Not found. " + why, Hint: hint}
		}
		out, err := exec.CommandContext(ctx, p, "--version").Output()
		if err != nil {
			return Check{State: Warn, Message: p + " failed to run: " + err.Error(), Hint: hint}
		}
		return Check{State: OK, Message: strings.TrimSpace(string(out)) + " (" + p + ")"}
	}}
}

const minNode = 22

func Node() Probe {
	hint := fmt.Sprintf("Install Node.js %d or newer: https://nodejs.org", minNode)
	p := Tool("node", "Most agents need Node.js.", hint)
	run := p.Run
	p.Run = func(ctx context.Context) Check {
		c := run(ctx)
		major, _, _ := strings.Cut(strings.TrimPrefix(c.Message, "v"), ".")
		if n, err := strconv.Atoi(major); c.State == OK && err == nil && n < minNode {
			c = Check{State: Fail, Message: c.Message + " is too old for agents", Hint: hint}
		}
		return c
	}
	return p
}

func Tools() []Probe {
	return []Probe{
		Node(),
		Tool("npm", "Required to install agents.", "Included with Node.js."),
		Tool("npx", "Required to run agents and MCP servers.", "Included with Node.js."),
	}
}

func Disk(dir string) Probe {
	return Probe{"disk", "Disk", func(context.Context) Check {
		d, err := backup.ReadDisk(dir)
		if err != nil {
			return Check{State: Warn, Message: "Unable to read free disk space"}
		}
		c := Check{State: OK, Message: fmt.Sprintf("%.1f GB of %.0f GB free", float64(d.Free)/(1<<30), float64(d.Total)/(1<<30))}
		if d.Level != backup.DiskOK {
			c.State = Warn
			if d.Level == backup.DiskCritical {
				c.State = Fail
			}
			c.Hint, c.Page = "Delete old backups or files, or expand the disk.", PageStorage
		}
		return c
	}}
}

func Port(addr string) Probe {
	return Probe{"port", "Port", func(context.Context) Check {
		if ln, err := net.Listen("tcp", addr); err == nil {
			ln.Close()
			return Check{State: OK, Message: addr + " is free"}
		} else if errors.Is(err, os.ErrPermission) {
			return Check{State: Fail, Message: "Permission denied to bind " + addr, Hint: "Ports below 1024 require root. Use a higher port like :7777."}
		}
		if info, err := AskServer(addr); err == nil {
			return Check{State: OK, Message: fmt.Sprintf("Acorn %s (%s) is running on %s", info.Version, info.Name, addr)}
		}
		return Check{State: Fail, Message: addr + " is already in use", Hint: "Stop the other process or start Acorn with --addr :7778."}
	}}
}

type ServerInfo struct {
	Name      string `json:"name"`
	Version   string `json:"version"`
	Nightlies bool   `json:"nightlies"`
}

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

func quote(p string) string {
	if strings.IndexFunc(p, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("/._-", r))
	}) < 0 {
		return filepath.Clean(p)
	}
	return "'" + strings.ReplaceAll(p, "'", `'\''`) + "'"
}
