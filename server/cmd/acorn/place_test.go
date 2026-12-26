package main

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func parsed(t *testing.T, args ...string) common {
	t.Helper()
	fs := flag.NewFlagSet("x", flag.ContinueOnError)
	var c common
	c.register(fs)
	if err := fs.Parse(args); err != nil {
		t.Fatal(err)
	}
	if err := c.resolve(); err != nil {
		t.Fatal(err)
	}
	return c
}

// "acorn pair" in a new shell must show the address the service uses, not
// the default one.
func TestCommandsRememberTheAddress(t *testing.T) {
	for _, k := range []string{"ACORN_DATA", "ACORN_ADDR", "ACORN_PUBLIC_URL", "ACORN_DOMAIN"} {
		t.Setenv(k, "")
	}
	dir := t.TempDir()
	if c := parsed(t, "--data", dir); c.addr != ":7777" || c.url != "" {
		t.Fatalf("a new folder: %+v", c)
	}
	if err := parsed(t, "--data", dir, "--addr", ":7899", "--url", "http://box:7899").savePlace(); err != nil {
		t.Fatal(err)
	}
	if c := parsed(t, "--data", dir); c.addr != ":7899" || serverURL(c) != "http://box:7899" {
		t.Errorf("not remembered: %+v", c)
	}
	if c := parsed(t, "--data", dir, "--addr", ":7001", "--url="); c.addr != ":7001" || c.url != "" {
		t.Errorf("a flag does not win: %+v", c)
	}
	d := parsed(t, "--data", t.TempDir(), "--domain", "Acorn.Example.com")
	if serverURL(d) != "https://acorn.example.com" || d.addr != "127.0.0.1:7777" {
		t.Errorf("with a domain: %+v %s", d, serverURL(d))
	}
}

// Without its domain a server is reached at its port again, and not only from
// its own machine.
func TestDomainTakenAway(t *testing.T) {
	for _, k := range []string{"ACORN_DATA", "ACORN_ADDR", "ACORN_PUBLIC_URL", "ACORN_DOMAIN"} {
		t.Setenv(k, "")
	}
	dir := t.TempDir()
	if err := parsed(t, "--data", dir, "--domain", "acorn.example.com").savePlace(); err != nil {
		t.Fatal(err)
	}
	c := parsed(t, "--data", dir, "--domain=")
	if c.domain != "" || c.url != "" || c.addr != ":7777" {
		t.Fatalf("the domain left something: %+v", c)
	}
	if err := c.savePlace(); err != nil {
		t.Fatal(err)
	}
	if c := parsed(t, "--data", dir); c.domain != "" || c.url != "" || c.addr != ":7777" {
		t.Errorf("it came back: %+v", c)
	}
}

// With the usual address in its place a server would go on without its domain,
// and then save that.
func TestDamagedPlaceIsNotReplaced(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, placeFile)
	if err := os.WriteFile(file, []byte(`{"domain": "acorn.exam`), 0o600); err != nil {
		t.Fatal(err)
	}
	fs := flag.NewFlagSet("x", flag.ContinueOnError)
	var c common
	c.register(fs)
	if err := fs.Parse([]string{"--data", dir}); err != nil {
		t.Fatal(err)
	}
	if err := c.resolve(); err == nil || !strings.Contains(err.Error(), file) {
		t.Errorf("resolve: %v", err)
	}
}
