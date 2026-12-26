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

// domainAddr is where a server with a domain listens for this machine.
const domainAddr = "127.0.0.1:7777"

type place struct {
	Addr   string `json:"addr,omitempty"`
	URL    string `json:"url,omitempty"`
	Domain string `json:"domain,omitempty"`
}

// readPlace returns an empty place for a server that saved none yet.
func readPlace(data string) (place, error) {
	var p place
	file := filepath.Join(data, placeFile)
	b, err := os.ReadFile(file)
	if errors.Is(err, iofs.ErrNotExist) {
		return p, nil
	}
	if errors.Is(err, iofs.ErrPermission) {
		return p, notYours(data)
	}
	if err == nil {
		err = json.Unmarshal(b, &p)
	}
	if err != nil {
		return p, fmt.Errorf("the address of the server cannot be read from %s: %w\n  Correct the file, or delete it and name the address again (--addr, --url or --domain)", file, err)
	}
	return p, nil
}

func (c common) savePlace() error {
	p := place{Addr: c.addr, URL: c.url, Domain: c.domain}
	if old, err := readPlace(c.data); err != nil || p == old {
		return err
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
	p, err := readPlace(d)
	if err != nil {
		return err
	}
	if !given(c.fs, "domain", "ACORN_DOMAIN") {
		c.domain = p.Domain
	}
	c.domain = strings.ToLower(strings.TrimSpace(c.domain))
	if p.Domain != "" && c.domain == "" {
		// The domain was taken away: what came with it goes, too.
		if p.URL == "https://"+p.Domain {
			p.URL = ""
		}
		if p.Addr == domainAddr {
			p.Addr = ""
		}
	}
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
			c.addr = domainAddr
		}
	}
	return nil
}

func isDir(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.IsDir()
}

func notYours(data string) error {
	return fmt.Errorf("the data folder %s belongs to another user. Run: sudo acorn %s", data, strings.Join(os.Args[1:], " "))
}

// becomeOwner makes a command that root runs on another user's data folder
// go on as that user. Files that root makes there would lock the server out.
// A file that the caller named must be open before: the owner of the data may
// not reach it. With docker the process keeps the right to use Docker, which
// the server itself does not have.
func becomeOwner(data string, docker bool) error {
	fi, err := os.Stat(data)
	if errors.Is(err, iofs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return notYours(data)
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || int(st.Uid) == os.Geteuid() {
		return nil
	}
	if os.Geteuid() != 0 {
		return notYours(data)
	}
	groups := []int{int(st.Gid)}
	if docker {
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
	b, err := json.MarshalIndent(struct {
		Addr string `json:"addr"`
		URL  string `json:"url"`
		Data string `json:"data"`
	}{c.addr, serverURL(c), c.data}, "", "  ")
	fmt.Println(string(b))
	return err
}
