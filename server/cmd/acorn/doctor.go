package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"acorn/internal/app"
	"acorn/internal/doctor"
)

func cmdDoctor(args []string) error {
	fs := flag.NewFlagSet("doctor", flag.ExitOnError)
	var c common
	c.register(fs)
	fs.Parse(args)
	seeAsService() // before resolve: root may read the file, the user "acorn" not
	if err := c.resolve(); err != nil {
		return err
	}
	if err := becomeOwner(c.data, false); err != nil {
		return err
	}
	fmt.Print("\n🌰 Acorn doctor\n\n")
	failed := 0
	for _, ch := range doctor.Run(context.Background(), app.MachineChecks(c.data, c.addr)) {
		mark := "✓"
		switch ch.State {
		case doctor.Warn:
			mark = "!"
		case doctor.Fail:
			mark = "✗"
			failed++
		}
		fmt.Printf("  %s %-16s %s\n", mark, ch.Name, ch.Message)
		if ch.Hint != "" {
			fmt.Printf("    %-16s → %s\n", "", ch.Hint)
		}
		if ch.Command != "" {
			fmt.Printf("    %-16s → Run: %s\n", "", ch.Command)
		}
	}
	fmt.Println()
	if failed > 0 {
		return fmt.Errorf("%d problem(s) found. Fix them and run acorn doctor again.", failed)
	}
	fmt.Println("Everything looks good.")
	return nil
}

// seeAsService takes over the settings of the installed service. The PATH of
// this shell says nothing about what the bots find.
func seeAsService() {
	file := "/etc/acorn.env"
	if os.Geteuid() != 0 {
		home, err := os.UserHomeDir()
		if err != nil {
			return
		}
		file = filepath.Join(home, ".config", "acorn", "env")
	}
	b, err := os.ReadFile(file)
	if err != nil {
		return // no installed service: this shell is all there is
	}
	for _, l := range strings.Split(string(b), "\n") {
		k, v, ok := strings.Cut(l, "=")
		if ok && (k == "PATH" || strings.HasPrefix(k, "ACORN_") && os.Getenv(k) == "") {
			os.Setenv(k, v)
		}
	}
}
