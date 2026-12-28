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

const systemData = "/var/lib/acorn/data"

const placeFile = "server.json"

const domainAddr = "127.0.0.1:7777"

type place struct {
	Addr   string `json:"addr,omitempty"`
	URL    string `json:"url,omitempty"`
	Domain string `json:"domain,omitempty"`
}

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

func given(fs *flag.FlagSet, name, env string) bool {
	set := os.Getenv(env) != ""
	fs.Visit(func(f *flag.Flag) { set = set || f.Name == name })
	return set
}

func (c *common) resolve() error {
	d, err := filepath.Abs(expandHome(c.data))
	if err != nil {
		return err
	}
	if !given(c.fs, "data", "ACORN_DATA") && !isDir(d) {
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

type ownerProcess struct{ data string }

func dropToOwnerOf(data string, docker bool) (ownerProcess, error) {
	owner := ownerProcess{data}
	fi, err := os.Stat(data)
	if errors.Is(err, iofs.ErrNotExist) {
		return owner, nil
	}
	if err != nil {
		return ownerProcess{}, notYours(data)
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || int(st.Uid) == os.Geteuid() {
		return owner, nil
	}
	if os.Geteuid() != 0 {
		return ownerProcess{}, notYours(data)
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
		return ownerProcess{}, err
	}
	if err := syscall.Setgid(int(st.Gid)); err != nil {
		return ownerProcess{}, err
	}
	if err := syscall.Setuid(int(st.Uid)); err != nil {
		return ownerProcess{}, err
	}
	if u, err := user.LookupId(strconv.Itoa(int(st.Uid))); err == nil {
		os.Setenv("HOME", u.HomeDir)
		os.Setenv("USER", u.Username)
	}
	_ = os.Chdir(data)
	return owner, nil
}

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
