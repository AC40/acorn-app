package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"time"

	"acorn/internal/api"
	"acorn/internal/release"
)

// cmdUpdate installs the newest release: a backup, the new program, a
// restart. When the new one does not come up, the old program and the database
// from before go back.
func cmdUpdate(args []string) error {
	fs := flag.NewFlagSet("update", flag.ExitOnError)
	var c common
	c.register(fs)
	checkOnly := fs.Bool("check", false, "only say whether there is a new version")
	force := fs.Bool("force", false, "install the release also when it is not newer")
	fs.Parse(args)

	ctx := context.Background()
	src := release.From(os.Getenv("ACORN_RELEASE_URL"))
	latest, err := src.Latest(ctx)
	if err != nil {
		return err
	}
	if !release.Newer(latest, api.Version) && !*force {
		fmt.Printf("Acorn %s is the newest version.\n", api.Version)
		return nil
	}
	fmt.Printf("Acorn %s is there. This is %s.\n", latest, api.Version)
	if *checkOnly {
		fmt.Println("Install it with: acorn update")
		return nil
	}
	if os.Getenv("ACORN_IN_IMAGE") != "" {
		return fmt.Errorf("this Acorn runs in Docker. Get the new image instead; see docs/SELF-HOSTING.md")
	}
	exe, err := os.Executable()
	if err == nil {
		exe, err = filepath.EvalSymlinks(exe)
	}
	if err != nil {
		return err
	}

	// Commands of their own: they go on as the owner of the data, and this one
	// keeps the right to change the program.
	var at place
	if out, err := exec.Command(exe, append([]string{"where"}, dataFlag(fs)...)...).Output(); err != nil || json.Unmarshal(out, &at) != nil {
		return fmt.Errorf("cannot find out where this server listens: %v", err)
	}

	fmt.Println("Downloading…")
	next, err := src.Download(ctx, exe, latest)
	if os.IsPermission(err) {
		return fmt.Errorf("this user may not change %s. Run: sudo acorn update", exe)
	}
	if err != nil {
		return err
	}
	defer os.Remove(next)

	b := exec.Command(exe, append([]string{"backup"}, dataFlag(fs)...)...)
	b.Stdout, b.Stderr = os.Stdout, os.Stderr
	if err := b.Run(); err != nil {
		return fmt.Errorf("the backup failed, so nothing was changed: %w", err)
	}

	database := func(what string) error {
		return run(append([]string{exe, "database", what}, dataFlag(fs)...))
	}
	before := exe + ".previous"
	if err := copyFile(exe, before); err != nil {
		return err
	}
	stop, start := serviceCommands()
	if stop != nil {
		fmt.Println("Restarting the server…")
		err := stop()
		if err == nil {
			err = database("save")
		}
		if err != nil {
			_ = start()
			return fmt.Errorf("nothing was changed: %w", err)
		}
	}
	if err := os.Rename(next, exe); err != nil {
		if stop != nil {
			_ = start()
		}
		return err
	}
	if stop == nil {
		fmt.Printf("  ✓ Acorn %s is installed. Restart the server to use it.\n", latest)
		return nil
	}
	rerr := start()
	if rerr == nil {
		// A big change of the database takes a while on a slow machine.
		if rerr = waitFor(at.Addr, latest, 3*time.Minute); rerr == nil {
			_ = database("forget")
			fmt.Printf("  ✓ Acorn %s is running.\n", latest)
			return nil
		}
	}
	// Back: the program, and the database when the new version changed its form.
	_ = stop()
	if err := os.Rename(before, exe); err != nil {
		return fmt.Errorf("the new version does not start (%v), and the old program could not go back: %w", rerr, err)
	}
	derr := database("back")
	if err := errors.Join(derr, start()); err != nil {
		return fmt.Errorf("the new version does not start (%v). %s is installed again, but: %w\n  Go back to the backup: acorn restore", rerr, api.Version, err)
	}
	if err := waitFor(at.Addr, api.Version, time.Minute); err != nil {
		return fmt.Errorf("the new version does not start (%v). %s is installed again, but does not answer.\n  Go back to the backup: acorn restore", rerr, api.Version)
	}
	return fmt.Errorf("the new version does not start (%v). %s runs again as before", rerr, api.Version)
}

func dataFlag(fs *flag.FlagSet) []string {
	if given(fs, "data", "ACORN_DATA") {
		return []string{"--data", fs.Lookup("data").Value.String()}
	}
	return nil
}

// copyFile keeps the running program in place until the new one replaces it
// in one step.
func copyFile(from, to string) error {
	b, err := os.ReadFile(from)
	if err != nil {
		return err
	}
	_ = os.Remove(to)
	return os.WriteFile(to, b, 0o755)
}

func run(cmd []string) error {
	out, err := exec.Command(cmd[0], cmd[1:]...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%v: %s", err, out)
	}
	return nil
}

// restartCommand restarts the service the installer made, or is nil.
func restartCommand() []string {
	home, _ := os.UserHomeDir()
	if runtime.GOOS == "darwin" {
		if _, err := os.Stat(filepath.Join(home, "Library/LaunchAgents/app.acorn.server.plist")); err == nil {
			return []string{"launchctl", "kickstart", "-k", "gui/" + strconv.Itoa(os.Getuid()) + "/app.acorn.server"}
		}
		return nil
	}
	if os.Geteuid() == 0 {
		if _, err := os.Stat("/etc/systemd/system/acorn.service"); err == nil {
			return []string{"systemctl", "restart", "acorn"}
		}
		return nil
	}
	if _, err := os.Stat(filepath.Join(home, ".config/systemd/user/acorn.service")); err == nil {
		return []string{"systemctl", "--user", "restart", "acorn"}
	}
	return nil
}

// serviceCommands stop and start the service the installer made, or are nil.
func serviceCommands() (stop, start func() error) {
	cmd := restartCommand()
	if cmd == nil {
		return nil, nil
	}
	if runtime.GOOS != "darwin" {
		with := func(verb string) func() error {
			c := slices.Clone(cmd)
			c[slices.Index(c, "restart")] = verb
			return func() error { return run(c) }
		}
		return with("stop"), with("start")
	}
	home, _ := os.UserHomeDir()
	domain := "gui/" + strconv.Itoa(os.Getuid())
	stop = func() error {
		err := run([]string{"launchctl", "bootout", domain + "/app.acorn.server"})
		if run([]string{"launchctl", "print", domain + "/app.acorn.server"}) != nil {
			return nil // it is gone, or was not there
		}
		return err
	}
	start = func() (err error) {
		for range 10 { // launchd says no while the old one still ends
			if err = run([]string{"launchctl", "bootstrap", domain, filepath.Join(home, "Library/LaunchAgents/app.acorn.server.plist")}); err == nil {
				return nil
			}
			time.Sleep(time.Second)
		}
		return err
	}
	return stop, start
}

// waitFor waits until the server answers with the version.
func waitFor(addr, version string, max time.Duration) error {
	client := http.Client{Timeout: 2 * time.Second}
	last := "it does not answer"
	for end := time.Now().Add(max); time.Now().Before(end); time.Sleep(500 * time.Millisecond) {
		resp, err := client.Get("http://127.0.0.1:" + port(addr) + "/api/info")
		if err != nil {
			continue
		}
		var info struct {
			Version string `json:"version"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&info)
		resp.Body.Close()
		if info.Version == version {
			return nil
		}
		last = "version " + info.Version + " answers"
	}
	return fmt.Errorf("%s", last)
}
