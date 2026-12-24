package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"acorn/internal/app"
	"acorn/internal/store"
)

type check struct {
	ok   bool
	warn bool
	name string
	msg  string
	hint string
}

func cmdDoctor(args []string) error {
	fs := flag.NewFlagSet("doctor", flag.ExitOnError)
	var c common
	c.register(fs)
	fs.Parse(args)
	if err := c.resolve(); err != nil {
		return err
	}
	fmt.Print("\n🌰 Acorn doctor\n\n")
	checks := []check{
		checkDataDir(c.data),
		checkMasterKey(c.data),
		checkDatabase(c.data),
		checkTool("node", "--version", "Node.js runs most ACP agents.", "Install Node.js 20 or newer: https://nodejs.org"),
		checkTool("npm", "--version", "npm installs ACP agents.", "It comes with Node.js."),
		checkTool("npx", "--version", "npx starts ACP agents and MCP servers.", "It comes with Node.js."),
		checkPort(c.addr),
		checkDisk(c.data),
	}
	failed := 0
	for _, ch := range checks {
		mark := "✓"
		switch {
		case !ch.ok && ch.warn:
			mark = "!"
		case !ch.ok:
			mark = "✗"
			failed++
		}
		fmt.Printf("  %s %-14s %s\n", mark, ch.name, ch.msg)
		if !ch.ok && ch.hint != "" {
			fmt.Printf("    %-14s → %s\n", "", ch.hint)
		}
	}
	fmt.Println()
	if failed > 0 {
		return fmt.Errorf("%d problem(s) found. Fix them and run acorn doctor again.", failed)
	}
	fmt.Println("Everything looks good.")
	return nil
}

func checkDataDir(dir string) check {
	ch := check{name: "Data folder"}
	fi, err := os.Stat(dir)
	if err != nil {
		ch.msg = dir + " does not exist"
		ch.hint = "Run: acorn setup"
		return ch
	}
	if !fi.IsDir() {
		ch.msg = dir + " is not a folder"
		return ch
	}
	probe := filepath.Join(dir, ".doctor-write-test")
	if err := os.WriteFile(probe, []byte("ok"), 0o600); err != nil {
		ch.msg = dir + " is not writable"
		ch.hint = "Check the folder's owner and permissions."
		return ch
	}
	os.Remove(probe)
	ch.ok, ch.msg = true, dir
	return ch
}

func checkMasterKey(dir string) check {
	ch := check{name: "Master key"}
	if os.Getenv("ACORN_MASTER_KEY") != "" {
		if _, err := app.LoadMasterKey(dir); err != nil {
			ch.msg = err.Error()
			return ch
		}
		ch.ok, ch.msg = true, "from ACORN_MASTER_KEY"
		return ch
	}
	path := filepath.Join(dir, app.MasterKeyFile)
	fi, err := os.Stat(path)
	if err != nil {
		ch.msg = "missing"
		ch.hint = "Run: acorn setup"
		return ch
	}
	if _, err := app.LoadMasterKey(dir); err != nil {
		ch.msg = err.Error()
		ch.hint = "Restore the key from your backup."
		return ch
	}
	if fi.Mode().Perm()&0o077 != 0 {
		ch.warn = true
		ch.msg = fmt.Sprintf("%s can be read by others (%o)", path, fi.Mode().Perm())
		ch.hint = "Run: chmod 600 " + path
		return ch
	}
	ch.ok, ch.msg = true, path
	return ch
}

func checkDatabase(dir string) check {
	ch := check{name: "Database"}
	path := app.DBPath(dir)
	if _, err := os.Stat(path); err != nil {
		ch.warn = true
		ch.msg = "not created yet"
		ch.hint = "It is created by acorn setup or acorn serve."
		return ch
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	st, err := store.Open(ctx, path, nil)
	if err != nil {
		ch.msg = err.Error()
		ch.hint = "Restore acorn.db from a backup, or move it away to start fresh."
		return ch
	}
	defer st.Close()
	v, _ := st.SchemaVersion(ctx)
	bots, _ := st.Bots(ctx)
	ch.ok, ch.msg = true, fmt.Sprintf("schema %d, %d bot(s)", v, len(bots))
	return ch
}

func checkTool(name, arg, why, hint string) check {
	ch := check{name: name, warn: true}
	p, err := exec.LookPath(name)
	if err != nil {
		ch.msg = "not found. " + why
		ch.hint = hint
		return ch
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, p, arg).Output()
	if err != nil {
		ch.msg = p + " does not run: " + err.Error()
		ch.hint = hint
		return ch
	}
	ch.ok, ch.msg = true, strings.TrimSpace(string(out))+" ("+p+")"
	return ch
}

func checkPort(addr string) check {
	ch := check{name: "Port"}
	ln, err := net.Listen("tcp", addr)
	if err == nil {
		ln.Close()
		ch.ok, ch.msg = true, addr+" is free"
		return ch
	}
	// Taken: is it Acorn?
	client := http.Client{Timeout: 3 * time.Second}
	resp, herr := client.Get("http://127.0.0.1:" + port(addr) + "/api/info")
	if herr == nil {
		defer resp.Body.Close()
		var info struct {
			Name    string `json:"name"`
			Version string `json:"version"`
		}
		if json.NewDecoder(resp.Body).Decode(&info) == nil && info.Version != "" {
			ch.ok, ch.msg = true, fmt.Sprintf("Acorn %s (%s) is running on %s", info.Version, info.Name, addr)
			return ch
		}
	}
	ch.msg = addr + " is used by another program"
	ch.hint = "Stop that program, or run Acorn with --addr :7778"
	return ch
}

func checkDisk(dir string) check {
	ch := check{name: "Disk"}
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		ch.warn = true
		ch.msg = "could not check free space"
		return ch
	}
	free := float64(st.Bavail) * float64(st.Bsize) / (1 << 30)
	ch.msg = fmt.Sprintf("%.1f GB free", free)
	if free < 2 {
		ch.warn = true
		ch.hint = "Bots and agents need space for files and installs. Free at least 2 GB."
		return ch
	}
	ch.ok = true
	return ch
}
