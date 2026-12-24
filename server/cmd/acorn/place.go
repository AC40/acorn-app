package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	iofs "io/fs"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// systemData is the data folder of a server that the installer set up for the
// whole machine (as root). It belongs to the user "acorn".
const systemData = "/var/lib/acorn/data"

// placeFile keeps how the server is reached, so that "acorn pair" in another
// shell shows the address the service really uses.
const placeFile = "server.json"

type place struct {
	Addr   string `json:"addr,omitempty"`
	URL    string `json:"url,omitempty"`
	Domain string `json:"domain,omitempty"`
}

func readPlace(data string) place {
	var p place
	if b, err := os.ReadFile(filepath.Join(data, placeFile)); err == nil {
		_ = json.Unmarshal(b, &p)
	}
	return p
}

func (c common) savePlace() error {
	p := place{Addr: c.addr, URL: c.url, Domain: c.domain}
	if p == readPlace(c.data) {
		return nil
	}
	b, _ := json.MarshalIndent(p, "", "  ")
	tmp := filepath.Join(c.data, "."+placeFile)
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(c.data, placeFile))
}

// given reports whether the user named the value, by a flag or a variable.
func given(fs *flag.FlagSet, name, env string) bool {
	set := os.Getenv(env) != ""
	fs.Visit(func(f *flag.Flag) { set = set || f.Name == name })
	return set
}

// resolve finds the data folder and fills in what the server saved there.
func (c *common) resolve() error {
	d, err := filepath.Abs(expandHome(c.data))
	if err != nil {
		return err
	}
	if !given(c.fs, "data", "ACORN_DATA") && !isDir(d) {
		// Another user may not even look into the folder of the server.
		if _, err := os.Stat(systemData); err == nil || errors.Is(err, iofs.ErrPermission) {
			d = systemData
		}
	}
	c.data = d
	if err := becomeOwner(d); err != nil {
		return err
	}
	p := readPlace(d)
	if !given(c.fs, "domain", "ACORN_DOMAIN") {
		c.domain = p.Domain
	}
	c.domain = strings.ToLower(strings.TrimSpace(c.domain))
	if !given(c.fs, "url", "ACORN_PUBLIC_URL") {
		c.url = p.URL
	}
	if c.domain != "" {
		c.url = "https://" + c.domain
	}
	if !given(c.fs, "addr", "ACORN_ADDR") {
		switch {
		case p.Addr != "":
			c.addr = p.Addr
		case c.domain != "":
			// The world comes in over https; this door is for the bots.
			c.addr = "127.0.0.1:7777"
		}
	}
	return nil
}

func isDir(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.IsDir()
}

// needsDocker: this command works with containers. Root started it, so it
// keeps the right to use Docker, which the server itself does not have.
var needsDocker bool

// becomeOwner makes a command that root runs on another user's data folder
// go on as that user. Files that root makes there would lock the server out.
func becomeOwner(data string) error {
	fi, err := os.Stat(data)
	if errors.Is(err, iofs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("the data folder %s belongs to another user. Run: sudo acorn %s", data, strings.Join(os.Args[1:], " "))
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || int(st.Uid) == os.Geteuid() {
		return nil
	}
	if os.Geteuid() != 0 {
		return fmt.Errorf("the data folder %s belongs to another user. Run: sudo acorn %s", data, strings.Join(os.Args[1:], " "))
	}
	groups := []int{int(st.Gid)}
	if needsDocker {
		if g, err := user.LookupGroup("docker"); err == nil {
			if id, err := strconv.Atoi(g.Gid); err == nil {
				groups = append(groups, id)
			}
		}
	}
	if err := syscall.Setgroups(groups); err != nil {
		return err
	}
	if err := syscall.Setgid(int(st.Gid)); err != nil {
		return err
	}
	if err := syscall.Setuid(int(st.Uid)); err != nil {
		return err
	}
	if u, err := user.LookupId(strconv.Itoa(int(st.Uid))); err == nil {
		os.Setenv("HOME", u.HomeDir)
		os.Setenv("USER", u.Username)
	}
	_ = os.Chdir(data) // the folder of root may be closed to the user
	return nil
}

// cmdWhere prints how the server is reached, for scripts.
func cmdWhere(args []string) error {
	fs := flag.NewFlagSet("where", flag.ExitOnError)
	var c common
	c.register(fs)
	fs.Parse(args)
	if err := c.resolve(); err != nil {
		return err
	}
	b, err := json.MarshalIndent(map[string]string{"addr": c.addr, "url": serverURL(c), "data": c.data}, "", "  ")
	fmt.Println(string(b))
	return err
}
