package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"acorn/internal/api"
	"acorn/internal/doctor"
	"acorn/internal/release"
	"acorn/internal/selfupdate"
)

// cmdUpdate installs the newest release: a backup, the new program, a
// restart. When the new one does not come up, the old program and the database
// from before go back.
func cmdUpdate(args []string) (err error) {
	fs := flag.NewFlagSet("update", flag.ExitOnError)
	var c common
	c.register(fs)
	checkOnly := fs.Bool("check", false, "only say whether there is a new version")
	force := fs.Bool("force", false, "install the release also when it is not newer")
	name := fs.String("service", "", "the service that runs the server (default: the one of the installer)")
	report := fs.String("report", "", "a file that says how far it is, for the app")
	nightly := fs.Bool("nightly", false, "for the timer of the installer: install when the server says that it is wanted and nothing works")
	auto := fs.String("auto", "", "on or off: install new versions at night without being asked, and do nothing now")
	fs.Parse(args)
	if *auto != "" {
		return setAuto(&c, *auto)
	}
	wanted := ""
	if *nightly || selfupdate.InTimer() {
		if os.Geteuid() != 0 {
			fmt.Println("The server does this by itself now. This timer is not needed any more: systemctl --user disable --now acorn-update.timer")
			return nil
		}
		if err := c.resolve(); err != nil {
			return err
		}
		var ok bool
		if wanted, ok = selfupdate.AwaitWord(context.Background(), c.data); !ok {
			fmt.Println("Nothing to install tonight.")
			return nil
		}
	}
	app := selfupdate.Reporter{Path: *report}
	app.Begin(api.Version)
	defer func() { app.End(err) }()

	ctx := context.Background()
	if os.Getenv("ACORN_IN_IMAGE") != "" && !*checkOnly {
		return fmt.Errorf("this Acorn runs in Docker, where the image is updated. Run this next to compose.yaml: docker compose pull && docker compose up -d")
	}
	if err := c.resolve(); err != nil && !*checkOnly {
		return err
	}
	// The server knows whether its user wants nightly versions.
	running, _ := doctor.AskServer(c.addr)
	found, err := release.From(os.Getenv("ACORN_RELEASE_URL"), os.Getenv("ACORN_RELEASE_KEY")).Latest(ctx, running.Nightlies || release.IsNightly(wanted))
	if err != nil {
		return err
	}
	latest := found.Version
	if wanted != "" && latest != wanted {
		fmt.Printf("Acorn %s is there now. It comes another night.\n", latest)
		return nil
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
	app.Found(latest)
	exe, err := os.Executable()
	if err == nil {
		exe, err = filepath.EvalSymlinks(exe)
	}
	if err != nil {
		return err
	}

	// A command of its own goes on as the owner of the data. This one keeps
	// the right to change the program.
	acorn := func(args ...string) *exec.Cmd { return exec.Command(exe, append(args, "--data", c.data)...) }

	fmt.Println("Downloading…")
	app.Step("Downloading Acorn " + latest)
	next, err := found.Download(ctx, exe)
	if os.IsPermission(err) {
		return fmt.Errorf("this user may not change %s. Run: sudo acorn update", exe)
	}
	if err != nil {
		return err
	}
	defer os.Remove(next)

	app.Step("Making a backup")
	b := acorn("backup")
	b.Stdout, b.Stderr = os.Stdout, os.Stderr
	if err := b.Run(); err != nil {
		return fmt.Errorf("the backup failed, so nothing was changed: %w", err)
	}
	s := findService(c.data)
	if *name != "" {
		s = namedService(*name)
	}
	if s.kind == noService {
		if err := copyFile(exe, exe+".previous"); err != nil {
			return err
		}
		if err := os.Rename(next, exe); err != nil {
			return err
		}
		fmt.Printf("  ✓ Acorn %s is installed. Restart the server to use it.\n", latest)
		return nil
	}
	fmt.Println("Restarting the server…")
	app.Step("Restarting the server")
	u := updater{exe: exe, stop: s.stop, start: s.start, app: &app,
		database: func(what string) error { return run(acorn("database", what)) },
		wait:     func(version string, max time.Duration) error { return waitFor(c.addr, version, max) }}
	if err := u.install(next, api.Version, latest); err != nil {
		return err
	}
	fmt.Printf("  ✓ Acorn %s is running.\n", latest)
	return nil
}

// setAuto keeps the choice where the server and the app read it.
func setAuto(c *common, to string) error {
	if to != "on" && to != "off" {
		return errors.New("--auto must be on or off")
	}
	if os.Getenv("ACORN_IN_IMAGE") != "" {
		return errors.New("this Acorn runs in Docker, where the image is updated")
	}
	if err := c.resolve(); err != nil {
		return err
	}
	if err := becomeOwner(c.data, false); err != nil {
		return err
	}
	ctx := context.Background()
	st, err := openStore(ctx, c.data)
	if err != nil {
		return err
	}
	defer st.Close()
	if err := selfupdate.KeepAuto(ctx, st, to == "on"); err != nil {
		return err
	}
	fmt.Println("Nightly updates are " + to + ".")
	return nil
}

// updater changes the program of an installed service.
type updater struct {
	exe         string // the program of the service
	stop, start func() error
	// database runs "acorn database": save, back or forget.
	database func(what string) error
	// wait returns when the server answers with this version.
	wait func(version string, max time.Duration) error
	app  *selfupdate.Reporter // hears when the old version goes back
}

// install puts the program next in the place of the one that runs. When the
// new version does not come up, the old program goes back, and the database
// when the new version changed its form.
func (u updater) install(next, old, latest string) error {
	before := u.exe + ".previous"
	if err := copyFile(u.exe, before); err != nil {
		return err
	}
	err := u.stop()
	if err == nil {
		err = u.database("save")
	}
	if err == nil {
		if err = os.Rename(next, u.exe); err != nil {
			err = errors.Join(err, u.database("forget")) // it holds all chats
		}
	}
	if err != nil {
		// A server that did not even stop answers all the same.
		if serr := u.start(); serr != nil && u.wait(old, 10*time.Second) != nil {
			return fmt.Errorf("the update was not installed: %w\n  The server did not start again: %w", err, serr)
		}
		return fmt.Errorf("nothing was changed: %w", err)
	}
	failure := u.start()
	if failure == nil {
		// A big change of the database takes a while on a slow machine.
		failure = u.wait(latest, 3*time.Minute)
	}
	if failure == nil {
		_ = u.database("forget") // a copy that stays does no harm
		return nil
	}
	u.app.Step("Going back to Acorn " + old)
	stopped := u.stop()
	if err := os.Rename(before, u.exe); err != nil {
		return fmt.Errorf("the new version does not start (%w), and the old program could not go back: %w", failure, err)
	}
	if err := errors.Join(stopped, u.database("back"), u.start()); err != nil {
		return fmt.Errorf("the new version does not start (%w). %s is installed again, but: %w\n  Go back to the backup: acorn restore", failure, old, err)
	}
	if err := u.wait(old, time.Minute); err != nil {
		return fmt.Errorf("the new version does not start (%w). %s is installed again, but %w.\n  Go back to the backup: acorn restore", failure, old, err)
	}
	return fmt.Errorf("the new version does not start (%w). %s runs again as before", failure, old)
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

func run(cmd *exec.Cmd) error {
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%w: %s", err, out)
	}
	return nil
}

// waitFor waits until the server answers with the version.
func waitFor(addr, version string, max time.Duration) error {
	for end := time.Now().Add(max); ; time.Sleep(500 * time.Millisecond) {
		info, err := doctor.AskServer(addr)
		if err == nil && info.Version == version {
			return nil
		}
		if err == nil {
			err = fmt.Errorf("version %s answers", info.Version)
		}
		if time.Now().After(end) {
			return err
		}
	}
}
