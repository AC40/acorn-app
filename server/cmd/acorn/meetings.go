package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"

	"acorn/internal/meetings"
	"acorn/internal/meetings/attendee"
	"acorn/internal/meetings/stack"
	"acorn/internal/store"
)

const meetingsUsage = `Usage:
  acorn meetings setup    Set up the program that joins calls, or update it
  acorn meetings status   Show how it is
  acorn meetings remove   Stop it and remove it (recordings stay)
`

// cmdMeetings looks after the containers that join calls. The running server
// finds what is made here by itself.
func cmdMeetings(args []string) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		fmt.Print(meetingsUsage)
		return nil
	}
	fs := flag.NewFlagSet("meetings "+args[0], flag.ExitOnError)
	var c common
	c.register(fs)
	seats := fs.Int("seats", 0, "how many calls can be joined at the same time (default 2)")
	force := fs.Bool("force", false, "do it even when a bot is in a call, or a recording was not fetched yet: that is lost")
	project := fs.String("project", os.Getenv("ACORN_JOINER_PROJECT"), "name of the containers, when two Acorns run on one computer")
	fs.Parse(args[1:])
	needsDocker = args[0] == "setup" || args[0] == "remove"
	if err := c.resolve(); err != nil {
		return err
	}
	if _, err := os.Stat(c.data); err != nil {
		return fmt.Errorf("Acorn is not set up in %s yet.\n  Run: acorn setup --data %s", c.data, c.data)
	}
	dir := filepath.Join(c.data, stack.Folder)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	docker := func() (*stack.Docker, error) {
		d, err := stack.FindDocker(ctx, true)
		if errors.Is(err, stack.ErrNoDocker) {
			return nil, errors.New("Docker is needed, and this user cannot use it here.\n  Install it with: curl -fsSL https://get.docker.com | sh\n  Then run this command again.")
		}
		return d, err
	}
	// idle says no while a call or a recording would be lost.
	idle := func(removing bool) error {
		if *force {
			return nil
		}
		path := filepath.Join(c.data, "acorn.db")
		if _, err := os.Stat(path); err != nil {
			return nil
		}
		st, err := store.Open(ctx, path, nil)
		if err != nil {
			return err
		}
		defer st.Close()
		calls, unsaved, err := meetings.InUse(ctx, st)
		switch {
		case err != nil:
			return err
		case calls > 0:
			return errors.New("A bot is in a call now, or still saves one.\n  Wait until it is over, or use --force: the call or its recording is lost then.")
		case unsaved > 0 && removing:
			return errors.New("A recording is still only in the program that joins calls.\n  Open the meeting in Acorn that says so and try again, or delete it. With --force the recording is lost.")
		}
		return nil
	}
	switch args[0] {
	case "setup":
		if why := stack.Supported(); why != "" {
			return errors.New(why)
		}
		if err := idle(false); err != nil {
			return err
		}
		d, err := docker()
		if err != nil {
			return err
		}
		_, p, err := net.SplitHostPort(c.addr)
		if err != nil {
			return fmt.Errorf("--addr is not an address: %w", err)
		}
		port, _ := strconv.Atoi(p)
		if port == 0 {
			return errors.New("--addr has no port")
		}
		fmt.Println("\n🌰 Setting up the program that joins calls")
		last := ""
		conn, err := stack.Install(ctx, d, stack.Options{Dir: dir, Project: *project, AcornPort: port, Seats: *seats}, func(step string, f float64) {
			if step != last {
				fmt.Printf("\n  %s", step)
				last = step
			}
			fmt.Printf("\r  %s  %3.0f %%", step, f*100)
		})
		fmt.Println()
		if err != nil {
			return err
		}
		fmt.Printf("\n  ✓ Ready: %d calls at the same time. Acorn uses it from now on.\n", conn.Seats)
		return nil
	case "status":
		conn, err := stack.Load(dir)
		if errors.Is(err, os.ErrNotExist) {
			fmt.Println("Not set up. Run: acorn meetings setup")
			return nil
		}
		if err != nil {
			return err
		}
		st, err := (&attendee.Client{URL: conn.URL, Key: conn.Key}).Status(ctx)
		if err != nil {
			return fmt.Errorf("it does not answer: %w\n  Look at the containers: docker compose -p %s ps", err, conn.Project)
		}
		fmt.Printf("  Version  %s\n  Seats    %d, %d in use\n  Waiting  %d\n  Zoom     %v\n", st.Version, st.Seats, st.Busy, st.Waiting, map[bool]string{true: "keys are there", false: "no keys"}[st.Zoom])
		if st.Acorn != nil && !*st.Acorn {
			fmt.Println("  !        The containers cannot reach Acorn. Let it listen on all addresses (--addr :7777), and look at the firewall. Until then the captions of the call are used.")
		}
		return nil
	case "remove":
		if err := idle(true); err != nil {
			return err
		}
		d, err := docker()
		if err != nil {
			return err
		}
		if err := stack.Stop(ctx, d, dir, true); err != nil {
			return err
		}
		fmt.Println("  ✓ Removed. Your recordings and notes are still in Acorn.")
		return nil
	}
	fmt.Print(meetingsUsage)
	return fmt.Errorf("unknown command: meetings %s", args[0])
}
